package rule

import (
	"strconv"
	"strings"
	"time"
)

// Throttle mode values for ThrottleConfig.Mode.
const (
	// ThrottleLeading fires the first message in a window immediately and
	// suppresses the rest. This is a rate limit, not a debounce.
	ThrottleLeading = "leading"
	// ThrottleTrailing holds the action for the length of the window and emits
	// only the last one produced within it. Actions only.
	ThrottleTrailing = "trailing"
)

// ThrottleConfig defines rate-limit settings for triggers or actions.
//
// Mode selects the edge:
//
//   - "leading" (default): the first message opens a window and is processed
//     immediately; everything else in that window is dropped. Output is
//     immediate but only the *first* value of a burst survives.
//   - "trailing": the first message opens a window but nothing fires yet;
//     each later message in the window replaces the pending one; when the
//     window closes the *last* value fires. Output is delayed by up to
//     `window` but reflects the settled state. Valid on actions only.
//
// Note that "trailing" is a fixed window measured from the first message, not
// the reset-on-every-message debounce common in UI code. A continuous stream
// therefore still emits once per window instead of starving forever.
type ThrottleConfig struct {
	Window string `json:"window" yaml:"window"`                 // Duration string: "5s", "1m", etc.
	Key    string `json:"key,omitempty" yaml:"key,omitempty"`   // Template key: "{@subject}", "{sensor_id}", etc. Defaults to full subject/path.
	Mode   string `json:"mode,omitempty" yaml:"mode,omitempty"` // "leading" (default) or "trailing"
}

// IsTrailing reports whether this throttle holds and emits the last value in
// the window rather than firing the first one immediately.
func (t *ThrottleConfig) IsTrailing() bool {
	return t != nil && t.Mode == ThrottleTrailing
}

// DeferSpec marks an evaluated action as belonging to a trailing-throttle
// window instead of executing immediately. The executing layer coalesces
// actions by Key and emits the last batch submitted before Window elapses.
//
// It carries no rule pointer on purpose: by the time a DeferSpec exists the
// action is fully evaluated (payload templated, forEach expanded), so a
// deferred batch survives a rule reload unchanged.
type DeferSpec struct {
	Key    string        `json:"key"`
	Window time.Duration `json:"window"`
}

// DeferredBatch is one trailing-throttle unit: every action a single rule
// produced for one trigger, keyed together. forEach fan-out stays in one batch
// so the whole batch is replaced as a unit — the "last value" is the last
// *batch*, never a single element of it.
type DeferredBatch struct {
	Key     string
	Window  time.Duration
	Actions []*Action
}

// Outcome is the result of evaluating a message: actions to run right now, and
// actions a trailing throttle is holding.
//
// The two are separate fields rather than one slice on purpose. A deferred
// action is indistinguishable from an immediate one by inspection, so a single
// slice would let any caller loop over "the actions" and publish a held one
// immediately — silently, with no error. Splitting them at the point of
// evaluation makes that mistake unrepresentable instead of merely documented.
type Outcome struct {
	// Immediate actions execute now, in order.
	Immediate []*Action
	// Deferred batches belong to a deferred.Coalescer, which emits the last
	// batch submitted per key when its window closes.
	Deferred []DeferredBatch
	// Errors holds one entry per matched rule whose action could not be built.
	// They are already logged and counted; a caller reads them to tell a failed
	// rule from one whose conditions did not match.
	Errors []error
}

// Empty reports whether evaluation produced no actions at all.
func (o Outcome) Empty() bool {
	return len(o.Immediate) == 0 && len(o.Deferred) == 0
}

// All returns every evaluated action, immediate and deferred alike, in
// evaluation order.
//
// This is for *inspection* — rule-cli, the web tester, assertions. Never
// execute the result: it discards the distinction the Outcome type exists to
// enforce. Deferred actions carry a non-nil Action.Defer if a caller needs to
// tell them apart for display.
func (o Outcome) All() []*Action {
	if len(o.Deferred) == 0 {
		return o.Immediate
	}
	all := make([]*Action, 0, len(o.Immediate)+len(o.Deferred))
	all = append(all, o.Immediate...)
	for _, b := range o.Deferred {
		all = append(all, b.Actions...)
	}
	return all
}

// Rule represents a generic rule with trigger and action
type Rule struct {
	// Name is an optional human label. It changes no behavior; it only makes
	// load errors, the web builder's sidebar, and YAML files easier to read.
	Name       string      `json:"name,omitempty" yaml:"name,omitempty"`
	Trigger    Trigger     `json:"trigger" yaml:"trigger"`
	Conditions *Conditions `json:"conditions,omitempty" yaml:"conditions,omitempty"`
	Action     Action      `json:"action" yaml:"action"`

	// index scopes throttle keys to this rule (not serialized): its position
	// for file-loaded rules (LoadRules), a never-reused number for KV-loaded
	// ones (ReplaceKVRuleSet)
	index int
}

// Trigger defines what initiates rule evaluation (NATS, HTTP, or Schedule)
type Trigger struct {
	NATS     *NATSTrigger     `json:"nats,omitempty" yaml:"nats,omitempty"`
	HTTP     *HTTPTrigger     `json:"http,omitempty" yaml:"http,omitempty"`
	Schedule *ScheduleTrigger `json:"schedule,omitempty" yaml:"schedule,omitempty"`
}

// Delivery mode values for NATSTrigger.Mode and NATSAction.Mode.
const (
	ModeJetStream = "jetstream"
	ModeCore      = "core"
)

// NATSTrigger represents a NATS subject-based trigger
type NATSTrigger struct {
	Subject string `json:"subject" yaml:"subject"`

	// Throttle rate-limits how often this subject is evaluated. Leading mode
	// only — a trigger throttle exists to skip evaluation cost, which trailing
	// mode cannot do. See ThrottleConfig.
	Throttle *ThrottleConfig `json:"throttle,omitempty" yaml:"throttle,omitempty"`
	// Debounce is the former name of Throttle. It is parsed only so that
	// rejectDebounce can refuse it.
	Debounce any `json:"debounce,omitempty" yaml:"debounce,omitempty"`

	// Mode selects the subscription transport: "jetstream" (default — durable
	// pull consumer, at-least-once) or "core" (plain NATS subscription,
	// at-most-once, no stream required). reply:true implies core.
	Mode string `json:"mode,omitempty" yaml:"mode,omitempty"`

	// Reply turns this subject into a request/reply service: the router subscribes
	// via core NATS (not JetStream) and answers each request via msg.Respond using
	// the rule's `respond` action. Queue, when set, joins a queue group so multiple
	// subscriber instances load-balance messages (core mode only).
	Reply bool   `json:"reply,omitempty" yaml:"reply,omitempty"`
	Queue string `json:"queue,omitempty" yaml:"queue,omitempty"`
}

// IsCore reports whether this trigger is served by a core NATS subscription
// rather than a JetStream consumer — either explicitly (mode: core) or
// implicitly (reply: true, which requires core request/reply transport).
func (t *NATSTrigger) IsCore() bool {
	return t.Reply || t.Mode == ModeCore
}

// NATSTriggerFilter selects which NATS-triggered rules a subscription transport
// evaluates. Each transport (JetStream consumer, core subscription) processes
// only its own rules so a subject covered by both never double-fires.
type NATSTriggerFilter func(t *NATSTrigger) bool

// JetStreamRuleFilter matches rules served by JetStream consumers.
func JetStreamRuleFilter(t *NATSTrigger) bool { return !t.IsCore() }

// CoreRuleFilter matches rules served by core NATS subscriptions.
func CoreRuleFilter(t *NATSTrigger) bool { return t.IsCore() }

// ScheduleTrigger represents a cron-based schedule trigger
type ScheduleTrigger struct {
	Cron     string `json:"cron" yaml:"cron"`
	Timezone string `json:"timezone,omitempty" yaml:"timezone,omitempty"`
}

// HTTPTrigger represents an HTTP endpoint-based trigger
type HTTPTrigger struct {
	Path   string `json:"path" yaml:"path"`
	Method string `json:"method,omitempty" yaml:"method,omitempty"` // Optional, defaults to all methods

	// Throttle rate-limits how often this path is evaluated. Leading mode only.
	Throttle *ThrottleConfig `json:"throttle,omitempty" yaml:"throttle,omitempty"`
	// Debounce is the former name of Throttle; see rejectDebounce.
	Debounce any `json:"debounce,omitempty" yaml:"debounce,omitempty"`

	// HMAC, when set, makes the inbound gateway verify a shared-secret HMAC over
	// the raw request body BEFORE the rule fires (fail-closed: bad/missing/
	// unverifiable signature → 401, rule never evaluates). HTTP triggers only.
	HMAC *HMACConfig `json:"hmac,omitempty" yaml:"hmac,omitempty"`
}

// HMACConfig configures fail-closed HMAC verification for an inbound webhook.
// With no Scheme it is the generic HMAC(secret, rawBody) carried in a header,
// used by GitHub, Shopify, and most providers. A named Scheme ("stripe",
// "slack", "standardwebhooks") selects a timestamp-signed vendor format with
// its headers and encoding fixed; only Secret is then set.
type HMACConfig struct {
	// Scheme selects a named signature format: "stripe", "slack", or
	// "standardwebhooks". Empty means the generic scheme configured by
	// Header/Algorithm/Encoding/Prefix, which must be unset with a named scheme.
	Scheme string `json:"scheme,omitempty" yaml:"scheme,omitempty"`
	// Header is the request header carrying the signature (e.g. "X-Hub-Signature-256").
	// Required for the generic scheme.
	Header string `json:"header,omitempty" yaml:"header,omitempty"`
	// Secret is the shared secret. Accepts a literal, an env reference
	// "${VAR}" (expanded at load time), or a KV reference "{@kv.bucket.key}"
	// (resolved at request time). Required.
	Secret string `json:"secret" yaml:"secret"`
	// Algorithm is the HMAC hash: "sha256" (default) or "sha1".
	Algorithm string `json:"algorithm,omitempty" yaml:"algorithm,omitempty"`
	// Encoding of the header's signature value: "hex" (default) or "base64".
	Encoding string `json:"encoding,omitempty" yaml:"encoding,omitempty"`
	// Prefix, if set, is stripped from the header value before decoding (e.g. "sha256=").
	Prefix string `json:"prefix,omitempty" yaml:"prefix,omitempty"`
}

// Action defines what happens when rule matches (NATS, HTTP, or Respond)
type Action struct {
	NATS    *NATSAction    `json:"nats,omitempty" yaml:"nats,omitempty"`
	HTTP    *HTTPAction    `json:"http,omitempty" yaml:"http,omitempty"`
	Respond *RespondAction `json:"respond,omitempty" yaml:"respond,omitempty"`

	// Defer is set by the Processor on evaluated actions held by a trailing
	// throttle. It is never authored in YAML: it is output, not config. A nil
	// Defer means execute immediately.
	Defer *DeferSpec `json:"-" yaml:"-"`

	// releases reopen the leading-throttle windows this action's rule claimed.
	releases []func()
}

// ReleaseThrottle reopens the leading-throttle windows that were opened for
// this action. Whoever executes an evaluated action must call it when the
// action fails: a throttle limits how often an action happens, and one that
// failed did not happen. It is a no-op for an unthrottled action.
func (a *Action) ReleaseThrottle() {
	for _, release := range a.releases {
		release()
	}
}

// RespondAction sends the evaluated payload back to the caller instead of
// publishing onward. On an HTTP-triggered rule it is written as the HTTP
// response; on a NATS trigger with `reply: true` it is sent via msg.Respond.
// It mirrors NATSAction's payload shape so the same templating helpers apply.
// A respond is a single terminal response, so it has no forEach/throttle.
type RespondAction struct {
	StatusCode  int               `json:"statusCode,omitempty" yaml:"statusCode,omitempty"` // HTTP only; defaults to 200; ignored for NATS replies
	Payload     string            `json:"payload,omitempty" yaml:"payload,omitempty"`
	Passthrough bool              `json:"passthrough,omitempty" yaml:"passthrough,omitempty"`
	Merge       bool              `json:"merge,omitempty" yaml:"merge,omitempty"`
	Headers     map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	RawPayload  []byte            `json:"-" yaml:"-"` // Populated during processing
}

// NATSAction represents publishing to a NATS subject
type NATSAction struct {
	Subject string `json:"subject" yaml:"subject"`

	// Mode selects the publish transport: "jetstream" (async publish, awaited
	// ack, requires a stream covering the subject) or "core" (fire-and-forget,
	// no ack). Empty inherits the global nats.publish.mode config.
	Mode string `json:"mode,omitempty" yaml:"mode,omitempty"`

	Payload     string            `json:"payload,omitempty" yaml:"payload,omitempty"`
	Passthrough bool              `json:"passthrough,omitempty" yaml:"passthrough,omitempty"`
	Merge       bool              `json:"merge,omitempty" yaml:"merge,omitempty"`
	Headers     map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	RawPayload  []byte            `json:"-" yaml:"-"` // Populated during processing

	// Request turns the publish into a NATS request/reply call (nc.Request).
	// Only honored on HTTP-triggered rules (the HTTP↔NATS bridge): the reply is
	// returned as the HTTP response. Timeout overrides the gateway default.
	Request bool   `json:"request,omitempty" yaml:"request,omitempty"`
	Timeout string `json:"timeout,omitempty" yaml:"timeout,omitempty"` // Duration string: "3s", "500ms"; defaults to 5s

	// DedupeKey names this action the same way on every delivery of a message:
	// a hash of the rule's definition (set by the loader), plus "-<i>" for
	// forEach element i (added by the processor). Never authored.
	DedupeKey string `json:"-" yaml:"-"`
	// MsgID, when set, is published as the Nats-Msg-Id header, so the output
	// stream drops a repeat of this publish within its duplicate window. Only
	// the JetStream subscription path sets it, from the source message's stream
	// sequence plus DedupeKey: anywhere else there is no sequence to tie it to.
	MsgID string `json:"-" yaml:"-"`

	// Array iteration fields for forEach functionality
	// ForEach must use template syntax: "{arrayField}" or "{nested.array}" or "{@items}"
	ForEach string      `json:"forEach,omitempty" yaml:"forEach,omitempty"`
	Filter  *Conditions `json:"filter,omitempty" yaml:"filter,omitempty"`

	// Throttle rate-limits this action. Gates the action as a unit: it is
	// applied before forEach expansion, so the key resolves against the trigger
	// context and a whole fan-out passes or is suppressed together.
	Throttle *ThrottleConfig `json:"throttle,omitempty" yaml:"throttle,omitempty"`
	// Debounce is the former name of Throttle; see rejectDebounce.
	Debounce any `json:"debounce,omitempty" yaml:"debounce,omitempty"`

	// Pre-computed at load time (nil for system fields or dynamic paths)
	forEachPath []string
}

// HTTPAction represents making an HTTP request
type HTTPAction struct {
	URL             string               `json:"url" yaml:"url"`
	Method          string               `json:"method" yaml:"method"`
	Payload         string               `json:"payload,omitempty" yaml:"payload,omitempty"`
	Passthrough     bool                 `json:"passthrough,omitempty" yaml:"passthrough,omitempty"`
	Merge           bool                 `json:"merge,omitempty" yaml:"merge,omitempty"`
	Headers         map[string]string    `json:"headers,omitempty" yaml:"headers,omitempty"`
	RawPayload      []byte               `json:"-" yaml:"-"` // Populated during processing
	Retry           *RetryConfig         `json:"retry,omitempty" yaml:"retry,omitempty"`
	PublishResponse *PublishResponseSpec `json:"publishResponse,omitempty" yaml:"publishResponse,omitempty"`

	// Array iteration fields for forEach functionality
	// ForEach must use template syntax: "{arrayField}" or "{nested.array}" or "{@items}"
	ForEach string      `json:"forEach,omitempty" yaml:"forEach,omitempty"`
	Filter  *Conditions `json:"filter,omitempty" yaml:"filter,omitempty"`

	// Throttle rate-limits this action. Gates the action as a unit: it is
	// applied before forEach expansion, so the key resolves against the trigger
	// context and a whole fan-out passes or is suppressed together.
	Throttle *ThrottleConfig `json:"throttle,omitempty" yaml:"throttle,omitempty"`
	// Debounce is the former name of Throttle; see rejectDebounce.
	Debounce any `json:"debounce,omitempty" yaml:"debounce,omitempty"`

	// Pre-computed at load time (nil for system fields or dynamic paths)
	forEachPath []string
}

// PublishResponseSpec describes how to publish an HTTP response body to NATS
// after a successful (2xx) HTTP request. The body is published as-is using
// passthrough semantics — no template processing on the response. Subject
// supports template syntax resolved against the trigger context only.
type PublishResponseSpec struct {
	Subject string `json:"subject" yaml:"subject"`
}

// RetryConfig defines retry behavior for HTTP actions
type RetryConfig struct {
	MaxAttempts  int    `json:"maxAttempts" yaml:"maxAttempts"`
	InitialDelay string `json:"initialDelay" yaml:"initialDelay"` // e.g., "1s"
	MaxDelay     string `json:"maxDelay" yaml:"maxDelay"`         // e.g., "30s"
}

// Conditions represents a group of conditions with a logical operator
type Conditions struct {
	Operator string       `json:"operator" yaml:"operator"` // "and" or "or"
	Items    []Condition  `json:"items" yaml:"items"`
	Groups   []Conditions `json:"groups,omitempty" yaml:"groups,omitempty"` // For nested condition groups
}

// Condition represents a single evaluation criterion with template-based variable resolution
//
// Both Field and Value now support template syntax for dynamic comparisons:
//
// Field Examples:
//   - Message field: "{temperature}"
//   - Nested field: "{sensor.reading.value}"
//   - System time: "{@time.hour}"
//   - Subject token: "{@subject.1}"
//   - KV lookup: "{@kv.sensor_config.{sensor_id}:max_temp}"
//
// Value Examples:
//   - Literal: 30
//   - Literal string: "active"
//   - Message field: "{threshold}"
//   - KV lookup: "{@kv.config.global:max_temperature}"
//   - System variable: "{@time.hour}"
//
// This enables powerful variable-to-variable comparisons:
//
//	field: "{temperature}"
//	operator: gt
//	value: "{@kv.sensor_config.{sensor_id}:max_temp}"
//
// Type preservation:
//   - Numbers remain numbers for accurate numeric comparison
//   - Strings remain strings
//   - Booleans remain booleans
//   - Type coercion is performed automatically when needed
type Condition struct {
	Field    string `json:"field" yaml:"field"`                     // Template: "{temperature}" or "{@time.hour}"
	Operator string `json:"operator" yaml:"operator"`               // eq, gt, contains, etc.
	Value    any    `json:"value,omitempty" yaml:"value,omitempty"` // Literal or template: 30 or "{@kv.config:max_temp}"

	// For array operators (any/all/none) - nested conditions to evaluate against array elements
	Conditions *Conditions `json:"conditions,omitempty" yaml:"conditions,omitempty"`

	// Pre-computed at load time for hot-path optimization.
	// Only populated for simple message field templates (no @ prefix, no nested braces).
	fieldVarName string   // extracted variable name, e.g., "temperature" from "{temperature}"
	fieldPath    []string // pre-split dot path, e.g., ["sensor", "reading", "value"]
	valueVarName string   // same for Value side when it's a template string
	valuePath    []string // pre-split dot path for Value
}

// SubjectContext provides access to NATS subject information for templates and conditions
type SubjectContext struct {
	Full   string   `json:"full"`   // Full subject: "sensors.temperature.room1"
	Tokens []string `json:"tokens"` // Split tokens: ["sensors", "temperature", "room1"]
	Count  int      `json:"count"`  // Token count: 3
}

// NewSubjectContext creates a SubjectContext from a NATS subject string
func NewSubjectContext(subject string) *SubjectContext {
	if subject == "" {
		return &SubjectContext{
			Full:   "",
			Tokens: []string{},
			Count:  0,
		}
	}

	tokens := strings.Split(subject, ".")
	return &SubjectContext{
		Full:   subject,
		Tokens: tokens,
		Count:  len(tokens),
	}
}

// Token safely retrieves a token by index, returns empty string if out of bounds
func (sc *SubjectContext) Token(index int) string {
	if index < 0 || index >= len(sc.Tokens) {
		return ""
	}
	return sc.Tokens[index]
}

// Field retrieves a subject field for template/condition processing
// Supports: "@subject", "@subject.0", "@subject.1", "@subject.count"
func (sc *SubjectContext) Field(fieldName string) (any, bool) {
	switch fieldName {
	case "@subject":
		return sc.Full, true
	case "@subject.count":
		return sc.Count, true
	default:
		// Check for indexed access: @subject.0, @subject.1, etc.
		if strings.HasPrefix(fieldName, "@subject.") {
			indexStr := fieldName[9:] // Remove "@subject."
			if index, err := strconv.Atoi(indexStr); err == nil {
				if token := sc.Token(index); token != "" {
					return token, true
				}
			}
		}
	}
	return nil, false
}

// QueryParams holds a request's decoded query string, one value per name.
//
// It is a named type rather than a bare map so it cannot be transposed with
// the headers argument at a ProcessHTTP call site — the two are otherwise
// identical to the compiler.
type QueryParams map[string]string

// HTTPRequestContext provides HTTP-specific context for rule evaluation
type HTTPRequestContext struct {
	Path       string      // Full path: "/webhooks/github/pr"
	PathTokens []string    // Tokens: ["webhooks", "github", "pr"]
	Method     string      // HTTP method: "POST", "GET", etc.
	Count      int         // Token count
	Query      QueryParams // Decoded query string, resolved via {@query.name}
}

// NewHTTPRequestContext creates an HTTPRequestContext from path, method, and
// query parameters. query may be nil for requests without a query string.
func NewHTTPRequestContext(path, method string, query QueryParams) *HTTPRequestContext {
	tokens := strings.Split(strings.Trim(path, "/"), "/")

	// Handle root path
	if len(tokens) == 1 && tokens[0] == "" {
		tokens = []string{}
	}

	return &HTTPRequestContext{
		Path:       path,
		PathTokens: tokens,
		Method:     method,
		Count:      len(tokens),
		Query:      query,
	}
}

// Token safely retrieves a path token by index
func (hc *HTTPRequestContext) Token(index int) string {
	if index < 0 || index >= len(hc.PathTokens) {
		return ""
	}
	return hc.PathTokens[index]
}

// Field retrieves an HTTP field for template/condition processing
// Supports: "@path", "@path.0", "@path.1", "@path.count", "@method"
func (hc *HTTPRequestContext) Field(fieldName string) (any, bool) {
	switch fieldName {
	case "@path":
		return hc.Path, true
	case "@path.count":
		return hc.Count, true
	case "@method":
		return hc.Method, true
	default:
		// Check for indexed access: @path.0, @path.1, etc.
		if strings.HasPrefix(fieldName, "@path.") {
			indexStr := fieldName[6:] // Remove "@path."
			if index, err := strconv.Atoi(indexStr); err == nil {
				if token := hc.Token(index); token != "" {
					return token, true
				}
			}
		}
	}
	return nil, false
}
