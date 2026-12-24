package rule

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	json "github.com/goccy/go-json"
	"github.com/google/uuid"

	"rule-router/internal/logger"
)

// TemplateEngine processes rule template strings.
type TemplateEngine struct {
	logger *logger.Logger
}

// NewTemplateEngine creates a new TemplateEngine.
func NewTemplateEngine(log *logger.Logger) *TemplateEngine {
	return &TemplateEngine{logger: log}
}

// Execute renders a template string using the provided context. Values go in as
// they are: a payload, a subject and a URL each have their own method below.
func (te *TemplateEngine) Execute(template string, context *EvaluationContext) (string, error) {
	return te.render(template, context, func(_ string, val any) (string, error) {
		return valueToString(val), nil
	})
}

// ExecutePayload renders an action's payload. In a JSON template, text is
// escaped, so a value cannot end the string it sits in and add fields of its
// own. The result must then be JSON, or the action fails: that covers what
// escaping cannot, such as text where the template expects a number.
func (te *TemplateEngine) ExecutePayload(template string, context *EvaluationContext) (string, error) {
	if !isJSONTemplate(template) {
		return te.Execute(template, context)
	}
	out, err := te.render(template, context, func(_ string, val any) (string, error) {
		if s, ok := val.(string); ok {
			return escapeJSON(s)
		}
		return valueToString(val), nil
	})
	if err != nil {
		return "", err
	}
	if !json.Valid([]byte(out)) {
		return "", errors.New("rendered payload is not valid JSON (is an unquoted variable missing, or not a number?)")
	}
	return out, nil
}

// ExecuteSubject renders a subject. A value may not add subject levels or
// wildcards, or a message could choose where the action publishes. {@subject}
// is exempt: it is the trigger's whole subject, so its dots are intended.
func (te *TemplateEngine) ExecuteSubject(template string, context *EvaluationContext) (string, error) {
	return te.render(template, context, func(name string, val any) (string, error) {
		s := valueToString(val)
		if name != "@subject" && strings.ContainsAny(s, ".*> \t\r\n") {
			return "", fmt.Errorf("{%s} is %q, which is not a single subject token", name, s)
		}
		return s, nil
	})
}

// ExecuteURL renders an action's URL. Each value is percent-encoded, so it stays
// inside the path segment or query value it was written in. The loader keeps
// variables out of the scheme and host (literalHost).
func (te *TemplateEngine) ExecuteURL(template string, context *EvaluationContext) (string, error) {
	out, err := te.render(template, context, func(_ string, val any) (string, error) {
		// QueryEscape encodes every reserved character; only its "+" for a
		// space is wrong in a path, and %20 is right in both.
		return strings.ReplaceAll(url.QueryEscape(valueToString(val)), "+", "%20"), nil
	})
	if err != nil || out == template {
		return out, err
	}
	// Encoding leaves dots alone, and a server reads these as "go up a level".
	path, _, _ := strings.Cut(out, "?")
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return "", fmt.Errorf("rendered URL has a %q path segment: %s", segment, out)
		}
	}
	return out, nil
}

// render resolves each variable, nested ones included, through
// EvaluationContext.evalVariable, which conditions share. text turns the
// resolved value into what goes in the output.
func (te *TemplateEngine) render(template string, context *EvaluationContext, text func(name string, val any) (string, error)) (string, error) {
	return replaceVariables(template, func(name string) (string, error) {
		val, found, err := context.evalVariable(name, 0)
		if err != nil {
			return "", err
		}
		// A variable that doesn't resolve renders as an empty string.
		// That's intentional (templates stay lenient), but it silently
		// masks typos like {sensor.reeding}, so leave a debug breadcrumb
		// for operators chasing blank fields.
		if !found {
			te.logger.Debug("template variable did not resolve; rendering empty",
				"variable", name)
		}
		return text(name, val)
	})
}

// replaceVariables is the single-pass scanner: it swaps each {...} token for
// what value returns and copies everything else.
func replaceVariables(template string, value func(name string) (string, error)) (string, error) {
	// Fast path: no variables
	if !strings.Contains(template, "{") {
		return template, nil
	}

	var sb strings.Builder
	// Heuristic: Allocate slightly more than input to account for expansion
	sb.Grow(len(template) * 2)

	for i := 0; i < len(template); i++ {
		if end := variableEnd(template, i); end >= 0 {
			s, err := value(template[i+1 : end])
			if err != nil {
				return "", err
			}
			sb.WriteString(s)
			i = end
			continue
		}
		sb.WriteByte(template[i])
	}

	return sb.String(), nil
}

// variableEnd returns the index of the brace that closes the variable starting
// at i, or -1 when no variable starts there. Quotes, spaces and the like inside
// the braces mean JSON structure; then the brace is literal text.
func variableEnd(template string, i int) int {
	if template[i] != '{' {
		return -1
	}
	if end := closingBrace(template, i); end >= 0 && isValidTemplateStructure(template[i+1:end]) {
		return end
	}
	return -1
}

// isJSONTemplate reports whether a payload template is a JSON object, array or
// string: it is JSON once every variable is a 0, which is valid both inside
// quotes and bare. "[ALERT] {msg}" is therefore plain text, and so is a template
// that starts with a variable.
func isJSONTemplate(template string) bool {
	t := strings.TrimSpace(template)
	if t == "" || !strings.ContainsRune(`{["`, rune(t[0])) || variableEnd(t, 0) >= 0 {
		return false
	}
	sample, _ := replaceVariables(t, func(string) (string, error) { return "0", nil })
	return json.Valid([]byte(sample))
}

// escapeJSON returns s as it is written between the quotes of a JSON string.
func escapeJSON(s string) (string, error) {
	b, err := json.MarshalWithOption(s, json.DisableHTMLEscape())
	if err != nil {
		return "", err
	}
	return string(b[1 : len(b)-1]), nil
}

// isValidTemplateStructure checks if the string inside braces looks like a valid variable.
// It allows nested braces {...} but enforces valid variable characters elsewhere.
// Valid chars: alphanumeric, _, ., :, (, ), =, /, -, @, ,
// Invalid chars: space, ", ', newline, etc.
func isValidTemplateStructure(s string) bool {
	length := len(s)
	if length == 0 {
		return false
	}

	for i := 0; i < length; i++ {
		c := s[i]
		if c == '{' {
			// Skip nested block - we assume inner blocks will be validated during recursion
			balance := 1
			for j := i + 1; j < length; j++ {
				if s[j] == '{' {
					balance++
				} else if s[j] == '}' {
					balance--
				}
				if balance == 0 {
					i = j // Advance i to the closing brace
					break
				}
			}
			if balance != 0 {
				return false // Unbalanced nested block
			}
		} else if c == '}' {
			return false // Should have been skipped by the loop above
		} else {
			if !isValidVariableChar(c) {
				return false
			}
		}
	}
	return true
}

func isValidVariableChar(c byte) bool {
	// [a-zA-Z0-9_.:()=/-,] + @
	//
	// The comma separates arguments in a parameterized function such as
	// {@random.int(1,100)}. Its absence here was an accident rather than a
	// design: '-' and '=' were already accepted, so {a-b} and {a=b} were already
	// treated as variables while {a,b} alone fell through as a literal. The web
	// builder's own template scanner (JsonTextarea.vue::substituteTemplates)
	// accepts any body without braces, quotes, or newlines, so it has always
	// allowed commas — this narrows a Go/JS divergence rather than opening one.
	//
	// The cost: {foo,bar} used to render literally and now renders as an empty
	// string, because it becomes a variable lookup that misses. Pinned by
	// TestTemplate_CommaMakesBracesAVariable.
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '_', '.', ':', '(', ')', '=', '/', '-', '@', ',':
		return true
	}
	return false
}

// processSystemFunction handles system functions: uuid4(), uuid7(), timestamp(),
// and the parameterized random.* family.
//
// The second return reports whether the name was recognized as a function at
// all. False means "not a function", and the caller falls back to ordinary
// variable resolution — so a name that merely ends in ')' is never silently
// eaten, which is the failure mode this signature exists to prevent.
//
// Note: Input 'function' string should not have the leading '@'
func processSystemFunction(function string, log *logger.Logger) (string, bool) {
	switch function {
	case "uuid4()":
		return uuid.New().String(), true
	case "uuid7()":
		id, err := uuid.NewV7()
		if err != nil {
			return "", true
		}
		return id.String(), true
	case "timestamp()":
		return time.Now().UTC().Format(time.RFC3339), true
	}

	// Parameterized functions. Keyed off a known namespace rather than "takes
	// arguments" so the check stays closed: adding a family here is deliberate,
	// and an unrelated name cannot wander into it.
	if strings.HasPrefix(function, randomPrefix) {
		value, err := randomValue(function)
		if err != nil {
			// The loader rejects malformed calls at load time, so reaching here
			// means the arguments came from a runtime-resolved template. Warn
			// rather than Debug: the result is an empty substitution, which can
			// silently invalidate a JSON payload.
			log.Warn("random function failed; rendering empty",
				"function", function,
				"error", err)
			return "", true
		}
		return value, true
	}

	return "", false
}

// valueToString converts a resolved value to the text a template renders.
func valueToString(value any) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case bool:
		return strconv.FormatBool(v)
	case map[string]any, []any:
		jsonBytes, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(jsonBytes)
	default:
		return fmt.Sprintf("%v", v)
	}
}
