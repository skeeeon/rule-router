package rule

import (
	"strings"
	"testing"

	"rule-router/internal/logger"
)

// The loader runs these checks, so the router refuses what lint refuses.
func TestLoaderRefusesMisspelledKey(t *testing.T) {
	_, err := NewLoader(logger.NewNop(), nil).ParseAndValidateYAML([]byte(
		"- trigger: {nats: {subject: a}}\n  condtions: {operator: and}\n  action: {nats: {subject: out, payload: '{}'}}\n"), "door")
	if err == nil || !strings.Contains(err.Error(), `door: `) || !strings.Contains(err.Error(), `unknown key "condtions"`) {
		t.Fatalf("error = %v, want it to name the source and the key", err)
	}
}

func TestCheckStrict(t *testing.T) {
	const action = "  action: {nats: {subject: out, payload: '{}'}}\n"
	cond := func(c string) string {
		return "- trigger: {nats: {subject: a}}\n  conditions: {operator: and, items: [" + c + "]}\n" + action
	}
	tests := []struct {
		name, yaml, wantErr string
	}{
		{"valid", cond(`{field: "{a}", operator: eq, value: 1}`), ""},
		{"empty file", "", ""},
		{"misspelled block", "- trigger: {nats: {subject: a}}\n  condtions: {operator: and}\n" + action, "condtions"},
		{"misspelled action key", "- trigger: {nats: {subject: a}}\n  action: {nats: {subject: out, foreach: '{items}'}}\n", "foreach"},
		{"recent as a number", cond(`{field: "{ts}", operator: recent, value: 300}`), "duration"},
		{"recent without a unit", cond(`{field: "{ts}", operator: recent, value: "300"}`), "duration"},
		{"recent as a duration", cond(`{field: "{ts}", operator: recent, value: 5m}`), ""},
		{"recent from a variable", cond(`{field: "{ts}", operator: recent, value: "{@kv.config.window}"}`), ""},
		{"in with one value", cond(`{field: "{a}", operator: in, value: x}`), "list"},
		{"in with a list", cond(`{field: "{a}", operator: in, value: [x, y]}`), ""},
		{"in from a variable", cond(`{field: "{a}", operator: in, value: "{allowed}"}`), ""},
		{"inside any", cond(`{field: "{l}", operator: any, conditions: {operator: and, items: [{field: "{ts}", operator: recent, value: 5}]}}`), "duration"},
		{"inside a filter", "- trigger: {nats: {subject: a}}\n  action: {nats: {forEach: '{l}', filter: {operator: and, items: [{field: '{a}', operator: not_in, value: x}]}, subject: out}}\n", "list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkStrict([]byte(tt.yaml))
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}
