//go:build js && wasm

// Command wasm compiles the rule engine to WebAssembly for the browser rule
// tester. It exposes two functions to JavaScript: evaluateRule() runs the same
// evaluation path as `rule-cli check`, and validateRules() the same checks as
// `rule-cli lint`, so results in the web UI match the daemon's.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"syscall/js"
	"time"
	_ "time/tzdata" // a browser has no zone files, so a rule with a timezone would not load

	"rule-router/internal/logger"
	"rule-router/internal/rule"
)

// evaluateOptions represents the options passed from JavaScript.
type evaluateOptions struct {
	TriggerType string                    `json:"triggerType"`
	Subject     string                    `json:"subject"`
	Path        string                    `json:"path"`
	Method      string                    `json:"method"`
	Headers     map[string]string         `json:"headers"`
	Query       rule.QueryParams          `json:"query"`
	KVMock      map[string]map[string]any `json:"kvMock"`
	MockTime    string                    `json:"mockTime"`
	Index       int                       `json:"ruleIndex"`
}

// evaluateResult is the JSON structure returned to JavaScript.
type evaluateResult struct {
	Matched         bool           `json:"matched"`
	Actions         []actionResult `json:"actions"`
	Error           string         `json:"error,omitempty"`
	ValidationError string         `json:"validationError,omitempty"`
}

type actionResult struct {
	Type        string            `json:"type"`
	Subject     string            `json:"subject,omitempty"`
	Mode        string            `json:"mode,omitempty"` // NATS publish mode override (jetstream/core)
	URL         string            `json:"url,omitempty"`
	Method      string            `json:"method,omitempty"`
	StatusCode  int               `json:"statusCode,omitempty"`
	Payload     string            `json:"payload"`
	Headers     map[string]string `json:"headers,omitempty"`
	Passthrough bool              `json:"passthrough"`

	// Deferred is set when a trailing-mode action throttle holds this action.
	// In production it fires at the end of DeferWindow, carrying whichever
	// batch was last submitted under DeferKey. The tester evaluates one message
	// at a time, so it shows the tag rather than simulating the wait.
	Deferred    bool   `json:"deferred,omitempty"`
	DeferWindow string `json:"deferWindow,omitempty"`
	DeferKey    string `json:"deferKey,omitempty"`
}

// withDefer copies the trailing-throttle tag from an evaluated action onto its
// JSON result, so the web tester can show that the action is held, not dropped.
func withDefer(res actionResult, a *rule.Action) actionResult {
	if a.Defer != nil {
		res.Deferred = true
		res.DeferWindow = a.Defer.Window.String()
		res.DeferKey = a.Defer.Key
	}
	return res
}

func evaluateRule(_ js.Value, args []js.Value) any {
	if len(args) < 3 {
		return errorResult("evaluateRule requires 3 arguments: yamlStr, messageStr, optionsJSON")
	}

	yamlStr := args[0].String()
	messageStr := args[1].String()
	optionsJSON := args[2].String()

	var opts evaluateOptions
	if err := json.Unmarshal([]byte(optionsJSON), &opts); err != nil {
		return errorResult(fmt.Sprintf("invalid options JSON: %v", err))
	}

	log := logger.NewNop()

	// Parse and validate rules from YAML
	var kvBuckets []string
	for bucket := range opts.KVMock {
		kvBuckets = append(kvBuckets, bucket)
	}
	loader := rule.NewLoader(log, kvBuckets)
	rules, err := loader.ParseAndValidateYAML([]byte(yamlStr), "web-tester")
	if err != nil {
		return marshalResult(evaluateResult{ValidationError: err.Error()})
	}
	if len(rules) == 0 {
		return marshalResult(evaluateResult{ValidationError: "no rules found in YAML"})
	}

	// Resolve rule index
	ruleIndex := opts.Index
	if ruleIndex < 0 || ruleIndex >= len(rules) {
		ruleIndex = 0
	}
	selectedRule := rules[ruleIndex : ruleIndex+1]

	// Set up KV context with mock data
	cache := rule.NewLocalKVCache(log)
	for bucket, keys := range opts.KVMock {
		for key, value := range keys {
			cache.Set(bucket, key, value)
		}
	}
	kvCtx := rule.NewKVContext(nil, log, cache)

	// Create processor. Mock time is an option rather than a later setter, so a
	// bad value is reported instead of quietly evaluating against the real clock.
	procOpts := []rule.Option{rule.WithKVContext(kvCtx)}
	if opts.MockTime != "" {
		t, err := time.Parse(time.RFC3339, opts.MockTime)
		if err != nil {
			return marshalResult(evaluateResult{Error: fmt.Sprintf("invalid mockTime %q (want RFC3339): %v", opts.MockTime, err)})
		}
		procOpts = append(procOpts, rule.WithTimeProvider(rule.NewMockTimeProvider(t)))
	}

	processor := rule.NewProcessor(log, procOpts...)
	if err := processor.LoadRules(selectedRule); err != nil {
		return marshalResult(evaluateResult{Error: fmt.Sprintf("failed to load rules: %v", err)})
	}

	// Process the message
	msgBytes := []byte(messageStr)
	headers := opts.Headers
	if headers == nil {
		headers = make(map[string]string)
	}

	// The tester displays every evaluated action, so it reads Outcome.All() and
	// marks trailing-throttled ones deferred rather than omitting them.
	var outcome rule.Outcome
	switch opts.TriggerType {
	case "http":
		path := opts.Path
		if path == "" {
			path = "/"
		}
		method := opts.Method
		if method == "" {
			method = "POST"
		}
		outcome, err = processor.ProcessHTTP(path, method, msgBytes, headers, opts.Query)
	case "schedule":
		// Fired once, as the cron would. There is no message to read.
		for _, r := range processor.ScheduleRules() {
			outcome, err = processor.ProcessSchedule(r)
		}
	default:
		subject := opts.Subject
		if subject == "" {
			subject = "test"
		}
		outcome, err = processor.ProcessNATS(subject, msgBytes, headers)
	}

	if err != nil {
		return marshalResult(evaluateResult{Error: fmt.Sprintf("processing error: %v", err)})
	}

	if len(outcome.Errors) > 0 {
		return marshalResult(evaluateResult{Error: fmt.Sprintf("the rule matched, but its action failed: %v", errors.Join(outcome.Errors...))})
	}

	actions := outcome.All()

	// Build result
	result := evaluateResult{
		Matched: len(actions) > 0,
		Actions: make([]actionResult, 0, len(actions)),
	}

	for _, a := range actions {
		if a.NATS != nil {
			payload := a.NATS.Payload
			if a.NATS.Passthrough && len(a.NATS.RawPayload) > 0 {
				payload = string(a.NATS.RawPayload)
			}
			result.Actions = append(result.Actions, withDefer(actionResult{
				Type:        "nats",
				Subject:     a.NATS.Subject,
				Mode:        a.NATS.Mode,
				Payload:     payload,
				Headers:     a.NATS.Headers,
				Passthrough: a.NATS.Passthrough,
			}, a))
		} else if a.HTTP != nil {
			payload := a.HTTP.Payload
			if a.HTTP.Passthrough && len(a.HTTP.RawPayload) > 0 {
				payload = string(a.HTTP.RawPayload)
			}
			result.Actions = append(result.Actions, withDefer(actionResult{
				Type:        "http",
				URL:         a.HTTP.URL,
				Method:      a.HTTP.Method,
				Payload:     payload,
				Headers:     a.HTTP.Headers,
				Passthrough: a.HTTP.Passthrough,
			}, a))
		} else if a.Respond != nil {
			payload := a.Respond.Payload
			if a.Respond.Passthrough && len(a.Respond.RawPayload) > 0 {
				payload = string(a.Respond.RawPayload)
			}
			status := a.Respond.StatusCode
			if status == 0 {
				status = 200
			}
			result.Actions = append(result.Actions, actionResult{
				Type:        "respond",
				StatusCode:  status,
				Payload:     payload,
				Headers:     a.Respond.Headers,
				Passthrough: a.Respond.Passthrough,
			})
		}
	}

	return marshalResult(result)
}

// validateRules(yaml, forKV) returns "" if the router would accept the file, or
// the reason it would not. forKV applies the rule for KV-stored files, which may
// not use ${VAR}. For a file rule each ${VAR} is empty here, since a browser has
// no environment.
func validateRules(_ js.Value, args []js.Value) any {
	if len(args) < 2 {
		return "validateRules requires 2 arguments: yamlStr, forKV"
	}
	data := []byte(args[0].String())
	loader := rule.NewLoader(logger.NewNop(), nil)
	if args[1].Bool() {
		loader = loader.DisallowEnv()
	}
	if _, err := loader.ParseAndValidateYAML(data, "this file"); err != nil {
		return err.Error()
	}
	if err := rule.CheckStrict(data); err != nil {
		return err.Error()
	}
	return ""
}

func errorResult(msg string) string {
	return marshalResult(evaluateResult{Error: msg})
}

func marshalResult(result evaluateResult) string {
	b, err := json.Marshal(result)
	if err != nil {
		return `{"error":"failed to marshal result"}`
	}
	return string(b)
}

func main() {
	js.Global().Set("evaluateRule", js.FuncOf(evaluateRule))
	js.Global().Set("validateRules", js.FuncOf(validateRules))

	// Block forever — WASM must stay alive for JS to call the registered function
	select {}
}
