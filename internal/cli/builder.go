// Package cli holds the interactive pieces behind rule-cli: the prompter that
// reads answers from a terminal, the rule builder that turns those answers into
// a rule, and the renderer that writes rules and scaffolding out as YAML.
package cli

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"rule-router/internal/rule"
)

// RuleBuilder interactively constructs a rule.Rule object.
type RuleBuilder struct {
	prompter Prompter
}

// NewRuleBuilder creates a new interactive rule builder.
func NewRuleBuilder(p Prompter) *RuleBuilder {
	return &RuleBuilder{prompter: p}
}

// BuildRules starts the interactive process to build one or more rules.
func (rb *RuleBuilder) BuildRules() ([]byte, error) {
	var rules []rule.Rule

	for {
		ruleNum := len(rules) + 1
		fmt.Printf("\n%s--- Building Rule %d ---%s\n", ColorGreen, ruleNum, ColorReset)

		r, err := rb.buildSingleRule()
		if err != nil {
			return nil, err
		}
		rules = append(rules, *r)

		addMore, err := rb.prompter.Confirm("Add another rule to this file?")
		if err != nil {
			return nil, err
		}
		if !addMore {
			break
		}
	}

	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)

	if err := encoder.Encode(rules); err != nil {
		return nil, fmt.Errorf("failed to marshal rules to YAML: %w", err)
	}

	yamlBytes := buf.Bytes()

	header := fmt.Sprintf("# Rule file created on %s\n#\n", time.Now().Format(time.RFC1123))
	if len(rules) > 1 {
		header += fmt.Sprintf("# Contains %d rules\n#\n", len(rules))
	}
	return append([]byte(header), yamlBytes...), nil
}

// buildSingleRule walks through trigger, conditions, and action for one rule.
func (rb *RuleBuilder) buildSingleRule() (*rule.Rule, error) {
	var r rule.Rule

	name, err := rb.prompter.Ask("Rule name (optional, e.g. \"Alert on high temperature\"):")
	if err != nil {
		return nil, err
	}
	r.Name = name

	// 1. Get Trigger
	trigger, err := rb.getTrigger()
	if err != nil {
		return nil, err
	}
	r.Trigger = *trigger

	// 2. Get Conditions
	conditions, err := rb.getConditions()
	if err != nil {
		return nil, err
	}
	r.Conditions = conditions

	// 3. Get Action
	action, err := rb.getAction()
	if err != nil {
		return nil, err
	}
	r.Action = *action

	return &r, nil
}

func (rb *RuleBuilder) getTrigger() (*rule.Trigger, error) {
	fmt.Printf("\n%s1. Trigger (What starts the rule?)%s\n", ColorBlue, ColorReset)
	choice, err := rb.prompter.Select("Select Trigger Type:", []string{"NATS (Message Bus)", "HTTP (Webhook)", "Schedule (Cron)"})
	if err != nil {
		return nil, err
	}

	var trigger rule.Trigger
	switch choice {
	case 0: // NATS
		subject, err := rb.prompter.Ask("Enter NATS Trigger Subject (e.g., 'sensors.temp.>'):")
		if err != nil {
			return nil, err
		}
		nt := &rule.NATSTrigger{Subject: subject}
		reply, err := rb.prompter.Confirm("Make this a request/reply service (answer requests via a respond action)?")
		if err != nil {
			return nil, err
		}
		if reply {
			nt.Reply = true
			if nt.Queue, err = rb.prompter.AskWithDefault("Enter queue group for load-balanced responders (press Enter for none):", ""); err != nil {
				return nil, err
			}
		} else {
			core, err := rb.prompter.Confirm("Subscribe via core NATS instead of JetStream (at-most-once, no stream required)?")
			if err != nil {
				return nil, err
			}
			if core {
				nt.Mode = rule.ModeCore
				if nt.Queue, err = rb.prompter.AskWithDefault("Enter queue group for load-balanced subscribers (press Enter for none):", ""); err != nil {
					return nil, err
				}
			}
		}
		if nt.Throttle, err = rb.getThrottle("Throttle this trigger (skip extra messages before the rule is evaluated)?", false); err != nil {
			return nil, err
		}
		trigger.NATS = nt
	case 1: // HTTP
		path, err := rb.prompter.Ask("Enter HTTP Trigger Path (e.g., '/webhooks/github'):")
		if err != nil {
			return nil, err
		}
		method, err := rb.prompter.AskWithDefault("Enter HTTP Method (e.g., 'POST', press Enter for all):", "")
		if err != nil {
			return nil, err
		}
		ht := &rule.HTTPTrigger{Path: path, Method: strings.ToUpper(method)}
		if hmac, err := rb.getHMAC(); err != nil {
			return nil, err
		} else if hmac != nil {
			ht.HMAC = hmac
		}
		if ht.Throttle, err = rb.getThrottle("Throttle this trigger (skip extra requests before the rule is evaluated)?", false); err != nil {
			return nil, err
		}
		trigger.HTTP = ht
	case 2: // Schedule
		fmt.Println("\n  Cron examples:")
		fmt.Println("    */5 * * * *    → Every 5 minutes")
		fmt.Println("    0 8 * * 1-5    → Weekdays at 8:00 AM")
		fmt.Println("    0 0 1 * *      → First day of each month at midnight")
		fmt.Println("    */5 * * * * *  → Every 5 seconds (6 fields: leading seconds)")
		cron, err := rb.prompter.Ask("Enter cron expression (5 fields: min hour dom month dow; 6 to lead with seconds):")
		if err != nil {
			return nil, err
		}
		tz, err := rb.prompter.AskWithDefault("Enter timezone (e.g., 'America/New_York', press Enter for system default):", "")
		if err != nil {
			return nil, err
		}
		trigger.Schedule = &rule.ScheduleTrigger{Cron: cron, Timezone: tz}
	}
	return &trigger, nil
}

// getHMAC optionally builds a fail-closed HMAC verification block for an HTTP
// trigger. Returns nil when the user declines. Declaring the block makes the
// gateway verify the signature over the raw body before the rule fires (bad or
// missing signature → 401); it is transport auth, not a rule condition.
func (rb *RuleBuilder) getHMAC() (*rule.HMACConfig, error) {
	add, err := rb.prompter.Confirm("Verify an HMAC signature on inbound requests (fail-closed 401)?")
	if err != nil || !add {
		return nil, err
	}

	// A named scheme fixes the header and encoding, so it needs only a secret.
	schemes := []struct{ scheme, label, secretDefault string }{
		{"", "generic (GitHub, Shopify, …)", "${WEBHOOK_SECRET}"},
		{"stripe", "stripe", "${STRIPE_WEBHOOK_SECRET}"},
		{"slack", "slack", "${SLACK_SIGNING_SECRET}"},
		{"standardwebhooks", "standardwebhooks (Svix, Clerk, Resend, …)", "${WEBHOOK_SECRET}"},
	}
	labels := make([]string, len(schemes))
	for i, s := range schemes {
		labels[i] = s.label
	}
	schemeIdx, err := rb.prompter.Select("  Signature scheme:", labels)
	if err != nil {
		return nil, err
	}
	chosen := schemes[schemeIdx]

	if chosen.scheme != "" {
		fmt.Println("  Secret accepts a literal, an env ref ${VAR}, or a KV ref {@kv.bucket.key}.")
		secret, err := rb.prompter.AskWithDefault("  Signing secret:", chosen.secretDefault)
		if err != nil {
			return nil, err
		}
		return &rule.HMACConfig{Scheme: chosen.scheme, Secret: strings.TrimSpace(secret)}, nil
	}

	header, err := rb.prompter.AskWithDefault("  Signature header:", "X-Hub-Signature-256")
	if err != nil {
		return nil, err
	}
	fmt.Println("  Secret accepts a literal, an env ref ${VAR}, or a KV ref {@kv.bucket.key}.")
	secret, err := rb.prompter.AskWithDefault("  Shared secret:", chosen.secretDefault)
	if err != nil {
		return nil, err
	}

	algorithm := "" // empty = sha256 default (omitted from YAML)
	algoIdx, err := rb.prompter.Select("  Hash algorithm:", []string{"sha256 (default)", "sha1"})
	if err != nil {
		return nil, err
	}
	if algoIdx == 1 {
		algorithm = "sha1"
	}
	encoding := "" // empty = hex default (omitted from YAML)
	encIdx, err := rb.prompter.Select("  Signature encoding:", []string{"hex (default)", "base64"})
	if err != nil {
		return nil, err
	}
	if encIdx == 1 {
		encoding = "base64"
	}
	prefix, err := rb.prompter.AskWithDefault("  Prefix to strip from the header value (e.g. 'sha256=', press Enter for none):", "")
	if err != nil {
		return nil, err
	}

	return &rule.HMACConfig{
		Header:    strings.TrimSpace(header),
		Secret:    strings.TrimSpace(secret),
		Algorithm: algorithm,
		Encoding:  encoding,
		Prefix:    prefix,
	}, nil
}

func (rb *RuleBuilder) getConditions() (*rule.Conditions, error) {
	fmt.Printf("\n%s2. Conditions (When should the rule run?)%s\n", ColorBlue, ColorReset)
	addConditions, err := rb.prompter.Confirm("Add conditions to this rule?")
	if err != nil || !addConditions {
		return nil, err
	}

	fmt.Println(ColorBlue + ContextHelp + ColorReset)
	return rb.getConditionsRecursive("  ")
}

func (rb *RuleBuilder) getConditionsRecursive(indent string) (*rule.Conditions, error) {
	op, err := rb.prompter.AskWithDefault(indent+"Logical operator for this group:", "and")
	if err != nil {
		return nil, err
	}
	conds := &rule.Conditions{Operator: op}

	fmt.Println(indent + "Enter conditions for this group (press Enter on 'Field' to finish):")
	for {
		// Get field with validation
		field, err := rb.getConditionField(indent + "  - ")
		if err != nil {
			return nil, err
		}
		if field == "" {
			break // User pressed Enter to finish
		}

		var operator string
		for {
			operator, err = rb.prompter.Ask(indent + "  - Operator:")
			if err != nil {
				return nil, err
			}
			if IsValidOperator(operator) {
				break
			}
			fmt.Println("    Invalid operator. Please try again.")
		}

		item := rule.Condition{Field: field, Operator: operator}

		// Handle array operators vs regular operators
		if operator == "any" || operator == "all" || operator == "none" {
			// Handle array operators
			fmt.Println(indent + "    Defining nested conditions for the array operator...")
			nested, err := rb.getConditionsRecursive(indent + "      ")
			if err != nil {
				return nil, err
			}
			item.Conditions = nested
		} else {
			// Handle all other (non-array) operators
			if operator != "exists" && operator != "not_exists" {
				// Get value with variable comparison support
				if operator == "in" || operator == "not_in" || operator == "recent" {
					if item.Value, err = rb.getTypedValue(indent+"  - ", operator); err != nil {
						return nil, err
					}
					conds.Items = append(conds.Items, item)
					continue
				}
				valueStr, valueType, err := rb.getConditionValue(indent+"  - ", field)
				if err != nil {
					return nil, err
				}

				// Store value based on type
				switch valueType {
				case "variable":
					// Variable comparison - store as template string
					item.Value = valueStr
				case "number":
					// Parse as number
					if f, err := strconv.ParseFloat(valueStr, 64); err == nil {
						item.Value = f
					} else {
						return nil, fmt.Errorf("invalid number: %s", valueStr)
					}
				case "boolean":
					// Parse as boolean
					if b, err := strconv.ParseBool(valueStr); err == nil {
						item.Value = b
					} else {
						return nil, fmt.Errorf("invalid boolean: %s", valueStr)
					}
				case "string":
					// Store as string
					item.Value = valueStr
				}
			}
		}

		conds.Items = append(conds.Items, item)
	}

	addGroup, err := rb.prompter.Confirm(indent + "Add a nested condition group?")
	if err != nil {
		return nil, err
	}
	if addGroup {
		nestedGroup, err := rb.getConditionsRecursive(indent + "  ")
		if err != nil {
			return nil, err
		}
		conds.Groups = append(conds.Groups, *nestedGroup)
	}

	return conds, nil
}

// getTypedValue prompts for the value of an operator that accepts one kind only:
// a list for in/not_in, a duration for recent. Anything else would load and then
// never match.
func (rb *RuleBuilder) getTypedValue(indent, operator string) (any, error) {
	prompt := indent + "Values, separated by commas (e.g., active, idle, 3):"
	if operator == "recent" {
		prompt = indent + "How recent, with a unit (e.g., 30s, 5m, 1h):"
	}
	for {
		answer, err := rb.prompter.Ask(prompt)
		if err != nil {
			return nil, err
		}
		answer = strings.TrimSpace(answer)
		if isTemplateVariable(answer) && !strings.Contains(answer, ",") {
			return answer, nil
		}
		if operator == "recent" {
			if _, err := time.ParseDuration(answer); err == nil {
				return answer, nil
			}
			fmt.Println("    Not a duration. Use a number and a unit, such as 30s or 5m.")
			continue
		}
		var list []any
		for _, part := range strings.Split(answer, ",") {
			if part = strings.TrimSpace(part); part != "" {
				list = append(list, parseLiteral(part))
			}
		}
		if len(list) > 0 {
			return list, nil
		}
		fmt.Println("    Enter at least one value.")
	}
}

// parseLiteral reads an unquoted number or boolean as one; everything else is
// text. Quotes force text, so "007" stays a string.
func parseLiteral(s string) any {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	if s == "true" || s == "false" {
		return s == "true"
	}
	return strings.Trim(s, "\"")
}

// getConditionField prompts for a condition field with validation and auto-fix
func (rb *RuleBuilder) getConditionField(indent string) (string, error) {
	prompt := indent + "Field (use {braces}, e.g., {temperature} or {@time.hour}):"

	for {
		field, err := rb.prompter.Ask(prompt)
		if err != nil {
			return "", err
		}

		// Empty input means user wants to finish
		if strings.TrimSpace(field) == "" {
			return "", nil
		}

		// Check if field uses template syntax
		if !isTemplateVariable(field) {
			fmt.Printf("%s    ⚠️  Field must use template syntax with {braces}%s\n", ColorYellow, ColorReset)

			// Offer auto-fix
			suggested := fmt.Sprintf("{%s}", strings.TrimSpace(field))
			answer, err := rb.prompter.AskWithDefault(fmt.Sprintf("    Did you mean %s?", suggested), "y")
			if err != nil {
				return "", err
			}
			if answer = strings.ToLower(answer); answer == "y" || answer == "yes" {
				fmt.Printf("%s    ✓ Using: %s%s\n", ColorGreen, suggested, ColorReset)
				return suggested, nil
			}

			// User declined auto-fix, prompt again
			fmt.Println("    Please enter field with {braces} or press Enter to skip.")
			continue
		}

		return field, nil
	}
}

// getConditionValue prompts for a condition value with support for variable comparisons
// Returns: (value string, value type, error)
// Value types: "variable", "number", "boolean", "string"
func (rb *RuleBuilder) getConditionValue(indent, field string) (string, string, error) {
	// Show helpful context about variable comparisons
	fmt.Printf("\n%s    💡 Value Types:%s\n", ColorBlue, ColorReset)
	fmt.Println("       1. Variable comparison: {threshold}, {@kv.config:max}, {@time.hour}")
	fmt.Println("       2. Literal number: 30, 25.5, -10")
	fmt.Println("       3. Literal boolean: true, false")
	fmt.Println("       4. Literal string: active, \"hello world\"")
	fmt.Printf("%s    Tip: Use variables for dynamic comparisons!%s\n\n", ColorBlue, ColorReset)

	prompt := indent + "Value (variable or literal):"

	for {
		valueStr, err := rb.prompter.Ask(prompt)
		if err != nil {
			return "", "", err
		}

		valueStr = strings.TrimSpace(valueStr)
		if valueStr == "" {
			fmt.Println("    Value cannot be empty. Please try again.")
			continue
		}

		// Check if it's a template variable
		if isTemplateVariable(valueStr) {
			// Validate template syntax
			varName := extractInnerField(valueStr)
			if varName == "" {
				fmt.Printf("%s    ✖ Invalid template syntax (empty variable name)%s\n", ColorYellow, ColorReset)
				fmt.Println("    Please enter a valid template like {field} or {@system.var}")
				continue
			}

			// Show what we detected
			fmt.Printf("%s    ✓ Variable comparison detected: %s%s\n", ColorGreen, valueStr, ColorReset)

			// Offer example of what this means
			fieldName := extractInnerField(field)
			fmt.Printf("    This will compare %s against %s dynamically\n", fieldName, varName)

			return valueStr, "variable", nil
		}

		// Try to parse as number
		if _, err := strconv.ParseFloat(valueStr, 64); err == nil {
			fmt.Printf("%s    ✓ Number literal: %s%s\n", ColorGreen, valueStr, ColorReset)
			return valueStr, "number", nil
		}

		// Try to parse as boolean
		if valueStr == "true" || valueStr == "false" {
			fmt.Printf("%s    ✓ Boolean literal: %s%s\n", ColorGreen, valueStr, ColorReset)
			return valueStr, "boolean", nil
		}

		// Default to string
		// Remove quotes if present (user might have added them)
		valueStr = strings.Trim(valueStr, "\"")
		fmt.Printf("%s    ✓ String literal: \"%s\"%s\n", ColorGreen, valueStr, ColorReset)
		return valueStr, "string", nil
	}
}

func (rb *RuleBuilder) getAction() (*rule.Action, error) {
	fmt.Printf("\n%s3. Action (What should the rule do?)%s\n", ColorBlue, ColorReset)
	choice, err := rb.prompter.Select("Select Action Type:", []string{"NATS (Publish Message)", "HTTP (Send Webhook)", "Respond (HTTP response / NATS reply)"})
	if err != nil {
		return nil, err
	}

	var action rule.Action
	switch choice {
	case 0: // NATS
		natsAction, err := rb.getNATSAction()
		if err != nil {
			return nil, err
		}
		action.NATS = natsAction
	case 1: // HTTP
		httpAction, err := rb.getHTTPAction()
		if err != nil {
			return nil, err
		}
		action.HTTP = httpAction
	case 2: // Respond
		respondAction, err := rb.getRespondAction()
		if err != nil {
			return nil, err
		}
		action.Respond = respondAction
	}
	return &action, nil
}

// getRespondAction builds a respond action that returns the evaluated payload to
// the caller. On an HTTP trigger it becomes the HTTP response; on a NATS trigger
// with reply:true it is sent via msg.Respond.
func (rb *RuleBuilder) getRespondAction() (*rule.RespondAction, error) {
	statusStr, err := rb.prompter.AskWithDefault("Enter HTTP status code (ignored for NATS replies):", "200")
	if err != nil {
		return nil, err
	}
	status, err := strconv.Atoi(strings.TrimSpace(statusStr))
	if err != nil {
		return nil, fmt.Errorf("invalid status code: %s", statusStr)
	}
	action := &rule.RespondAction{StatusCode: status}
	body, err := rb.getBody(`{"status": "ok", "id": "{@uuid7()}"}`)
	if err != nil {
		return nil, err
	}
	action.Payload, action.Passthrough, action.Merge, action.Headers = body.payload, body.passthrough, body.merge, body.headers
	return action, nil
}

func (rb *RuleBuilder) getNATSAction() (*rule.NATSAction, error) {
	forEach, filter, err := rb.getForEach()
	if err != nil {
		return nil, err
	}
	action := &rule.NATSAction{ForEach: forEach, Filter: filter}

	if action.Subject, err = rb.prompter.Ask("Enter NATS Action Subject (e.g., 'alerts.high_temp.{device_id}'):"); err != nil {
		return nil, err
	}
	if action.Mode, err = rb.prompter.AskWithDefault("Enter publish mode override ('jetstream' or 'core', press Enter to inherit global config):", ""); err != nil {
		return nil, err
	}
	if action.Request, err = rb.prompter.Confirm("Make this a request and return the reply as the HTTP response (HTTP trigger / bridge only)?"); err != nil {
		return nil, err
	}
	if action.Request {
		if action.Timeout, err = rb.prompter.AskWithDefault("Enter request timeout (e.g., '3s', press Enter for default 5s):", ""); err != nil {
			return nil, err
		}
	}

	body, err := rb.getBody(defaultPayload(forEach))
	if err != nil {
		return nil, err
	}
	action.Payload, action.Passthrough, action.Merge, action.Headers = body.payload, body.passthrough, body.merge, body.headers

	action.Throttle, err = rb.getThrottle("Throttle this action?", !action.Request)
	return action, err
}

func (rb *RuleBuilder) getHTTPAction() (*rule.HTTPAction, error) {
	forEach, filter, err := rb.getForEach()
	if err != nil {
		return nil, err
	}
	action := &rule.HTTPAction{ForEach: forEach, Filter: filter}

	if action.Method, err = rb.prompter.AskWithDefault("Enter HTTP Method:", "POST"); err != nil {
		return nil, err
	}
	action.Method = strings.ToUpper(action.Method)
	if action.URL, err = rb.prompter.Ask("Enter HTTP Action URL (e.g., 'https://api.example.com/alerts/{device_id}'):"); err != nil {
		return nil, err
	}

	body, err := rb.getBody(defaultPayload(forEach))
	if err != nil {
		return nil, err
	}
	action.Payload, action.Passthrough, action.Merge, action.Headers = body.payload, body.passthrough, body.merge, body.headers

	if action.Retry, err = rb.getRetry(); err != nil {
		return nil, err
	}
	if action.PublishResponse, err = rb.getPublishResponse(); err != nil {
		return nil, err
	}
	action.Throttle, err = rb.getThrottle("Throttle this action?", true)
	return action, err
}

// getForEach asks whether to run the action once per array element, and for the
// filter that selects elements. Returns "" and nil when the user declines.
func (rb *RuleBuilder) getForEach() (string, *rule.Conditions, error) {
	cardinality, err := rb.prompter.Select("Select Action Cardinality:", []string{"Single Action", "ForEach (Batch) Action"})
	if err != nil || cardinality == 0 {
		return "", nil, err
	}
	field, err := rb.getForEachField()
	if err != nil {
		return "", nil, err
	}
	fmt.Println("In this action {field} reads the array element and {@msg.field} the whole message.")

	addFilter, err := rb.prompter.Confirm("Add a filter to process only some elements?")
	if err != nil || !addFilter {
		return field, nil, err
	}
	fmt.Println("\n" + ColorBlue + "Filter Conditions" + ColorReset)
	fmt.Println("These are checked against each element. Values can be variables too: {value} gt {@msg.threshold}")
	filter, err := rb.getConditionsRecursive("    ")
	return field, filter, err
}

// actionBody is the part every action type shares.
type actionBody struct {
	payload            string
	passthrough, merge bool
	headers            map[string]string
}

func defaultPayload(forEach string) string {
	if forEach != "" {
		return `{"element_id": "{id}", "processed_at": "{@timestamp()}"}`
	}
	return `{"message": "Rule matched and processed.", "processed_at": "{@timestamp()}"}`
}

// getBody asks what the action sends: a template, the incoming message as it is,
// or the message with extra fields merged in. Then any headers.
func (rb *RuleBuilder) getBody(defaultPayload string) (actionBody, error) {
	var body actionBody
	kind, err := rb.prompter.Select("What should the action send?", []string{
		"A new payload",
		"The incoming message, unchanged (passthrough)",
		"The incoming message with fields added or replaced (merge)",
	})
	if err != nil {
		return body, err
	}
	body.passthrough, body.merge = kind == 1, kind == 2
	if !body.passthrough {
		fmt.Println("  Quote text variables: \"name\": \"{name}\". Leave a number unquoted only if the sender always includes it.")
		if body.payload, err = rb.prompter.AskWithDefault("Payload, on one line:", defaultPayload); err != nil {
			return body, err
		}
	}

	addHeaders, err := rb.prompter.Confirm("Add headers?")
	if err != nil || !addHeaders {
		return body, err
	}
	body.headers = make(map[string]string)
	for {
		line, err := rb.prompter.Ask("  Header as 'Name: value' (press Enter to finish):")
		if err != nil {
			return body, err
		}
		if line == "" {
			return body, nil
		}
		name, value, found := strings.Cut(line, ":")
		if name = strings.TrimSpace(name); !found || name == "" {
			fmt.Println("  Use the form 'Name: value'.")
			continue
		}
		body.headers[name] = strings.TrimSpace(value)
	}
}

// getThrottle optionally builds a throttle block. Only an action can hold a
// message back, so the mode is not offered for a trigger.
func (rb *RuleBuilder) getThrottle(question string, allowTrailing bool) (*rule.ThrottleConfig, error) {
	want, err := rb.prompter.Confirm(question)
	if err != nil || !want {
		return nil, err
	}
	cfg := &rule.ThrottleConfig{}
	if cfg.Window, err = rb.getDuration("  Window:", "5s"); err != nil {
		return nil, err
	}
	if allowTrailing {
		mode, err := rb.prompter.Select("  Which message goes through?", []string{
			"The first in each window (leading)",
			"The last, when the window closes (trailing)",
		})
		if err != nil {
			return nil, err
		}
		if mode == 1 {
			cfg.Mode = rule.ThrottleTrailing
		}
	}
	cfg.Key, err = rb.prompter.AskWithDefault("  Throttle separately for each (e.g., '{device_id}', press Enter for the subject or path):", "")
	return cfg, err
}

// getRetry optionally builds the retry block of an HTTP action.
func (rb *RuleBuilder) getRetry() (*rule.RetryConfig, error) {
	answer, err := rb.prompter.AskWithDefault("How many attempts if the request fails (1 = no retry)?", "3")
	if err != nil {
		return nil, err
	}
	attempts, err := strconv.Atoi(answer)
	if err != nil {
		return nil, fmt.Errorf("invalid number of attempts: %s", answer)
	}
	if attempts <= 1 {
		return nil, nil
	}
	retry := &rule.RetryConfig{MaxAttempts: attempts}
	if retry.InitialDelay, err = rb.getDuration("  Delay before the first retry:", "1s"); err != nil {
		return nil, err
	}
	retry.MaxDelay, err = rb.getDuration("  Longest delay between retries:", "30s")
	return retry, err
}

// getDuration asks until the answer is a duration the loader accepts.
func (rb *RuleBuilder) getDuration(question, defaultVal string) (string, error) {
	for {
		answer, err := rb.prompter.AskWithDefault(question, defaultVal)
		if err != nil {
			return "", err
		}
		if d, err := time.ParseDuration(answer); err == nil && d > 0 {
			return answer, nil
		}
		fmt.Println("  Use a number and a unit, such as 500ms, 30s or 5m.")
	}
}

// getPublishResponse asks whether to capture the HTTP response body and republish
// it to a NATS subject. Returns nil if the user declines.
func (rb *RuleBuilder) getPublishResponse() (*rule.PublishResponseSpec, error) {
	want, err := rb.prompter.Confirm("Publish the HTTP response body to a NATS subject on success?")
	if err != nil {
		return nil, err
	}
	if !want {
		return nil, nil
	}
	subject, err := rb.prompter.Ask("Enter NATS subject for the response (templates resolve against trigger context, e.g., 'poll.devices.{device_id}.status'):")
	if err != nil {
		return nil, err
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return nil, errors.New("publishResponse subject cannot be empty")
	}
	return &rule.PublishResponseSpec{Subject: subject}, nil
}

// getForEachField prompts for a forEach field with validation and auto-fix
func (rb *RuleBuilder) getForEachField() (string, error) {
	prompt := "Enter path to array field (use {braces}, e.g., {notifications} or {data.items}):"

	for {
		field, err := rb.prompter.Ask(prompt)
		if err != nil {
			return "", err
		}

		field = strings.TrimSpace(field)
		if field == "" {
			return "", errors.New("forEach field cannot be empty")
		}

		// Check if field uses template syntax
		if !isTemplateVariable(field) {
			fmt.Printf("%s    ⚠️  ForEach field must use template syntax with {braces}%s\n", ColorYellow, ColorReset)

			// Offer auto-fix
			suggested := fmt.Sprintf("{%s}", field)
			answer, err := rb.prompter.AskWithDefault(fmt.Sprintf("    Did you mean %s?", suggested), "y")
			if err != nil {
				return "", err
			}
			if answer = strings.ToLower(answer); answer == "y" || answer == "yes" {
				fmt.Printf("%s    ✓ Using: %s%s\n", ColorGreen, suggested, ColorReset)
				return suggested, nil
			}

			// User declined auto-fix, prompt again
			fmt.Println("    Please enter field with {braces}.")
			continue
		}

		// Additional validation: forEach cannot contain wildcards
		innerField := extractInnerField(field)
		if strings.Contains(innerField, "*") || strings.Contains(innerField, ">") {
			fmt.Printf("%s    ✖ ForEach field cannot contain wildcards (* or >)%s\n", ColorYellow, ColorReset)
			fmt.Println("    Please enter a specific array path.")
			continue
		}

		return field, nil
	}
}

// isTemplateVariable checks if a string is a template variable with {braces}
func isTemplateVariable(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")
}

// extractInnerField extracts the content from {field} -> field
func extractInnerField(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		return s[1 : len(s)-1]
	}
	return s
}
