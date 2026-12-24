package rule

import (
	"strings"
	"testing"
	"time"

	json "github.com/goccy/go-json"
)

func TestExecutePayload(t *testing.T) {
	const quoted = `{"level":"info","msg":"{v}"}`
	const bare = `{"level":"info","v":{v}}`

	tests := []struct {
		name     string
		template string
		value    any
		want     string // "" means the payload is refused
	}{
		{"plain text", quoted, "all good", `{"level":"info","msg":"all good"}`},
		{"quotes, backslash and newline", quoted, "a \"b\" \\ c\nd", `{"level":"info","msg":"a \"b\" \\ c\nd"}`},
		{"HTML and non-ASCII are left alone", quoted, "<b> & é", `{"level":"info","msg":"<b> & é"}`},
		{"a value cannot add a field", quoted, `x","level":"critical`, `{"level":"info","msg":"x\",\"level\":\"critical"}`},
		{"a value is not a template", quoted, "{level}", `{"level":"info","msg":"{level}"}`},
		{"number, bare", bare, 21.5, `{"level":"info","v":21.5}`},
		{"numeric text, bare", bare, "21.5", `{"level":"info","v":21.5}`},
		{"object, bare", bare, map[string]any{"a": `q"q`}, `{"level":"info","v":{"a":"q\"q"}}`},
		{"a bare value cannot add a field", bare, `1,"level":"critical"`, ""},
		{"text where a number belongs", bare, "abc", ""},
		{"missing, bare", bare, nil, ""},
		{"missing, quoted", quoted, nil, `{"level":"info","msg":""}`},
		{"object in quotes", quoted, map[string]any{"a": "b"}, ""},
		{"array template", `["{v}"]`, `a"b`, `["a\"b"]`},
		{"string template", `"{v}"`, `a"b`, `"a\"b"`},

		{"plain text template", `note: {v}`, `say "hi"`, `note: say "hi"`},
		{"plain text that starts like an array", `[ALERT] {v}`, `say "hi"`, `[ALERT] say "hi"`},
		{"only a variable", `{v}`, `say "hi"`, `say "hi"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := newTemplateTestContext(map[string]any{"v": tt.value, "level": "x"}, "a.b", time.Now())
			got, err := newTestTemplateEngine().ExecutePayload(tt.template, ctx)
			if (err != nil) != (tt.want == "") {
				t.Fatalf("got %q, error %v; want %q", got, err, tt.want)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExecuteSubject(t *testing.T) {
	tests := []struct {
		name     string
		template string
		value    any
		want     string // "" means the subject is refused
	}{
		{"one token", "alerts.{v}.door", "kc-1", "alerts.kc-1.door"},
		{"number", "alerts.{v}", 7, "alerts.7"},
		{"dots", "alerts.{v}.door", "kc.evt.other", ""},
		{"decimal number", "alerts.{v}", 21.5, ""},
		{"wildcards", "alerts.{v}", "*", ""},
		{"full wildcard", "alerts.{v}", ">", ""},
		{"space", "alerts.{v}", "a b", ""},
		{"subject token", "copy.{@subject.1}", nil, "copy.temp"},
		{"whole trigger subject keeps its dots", "copy.{@subject}", nil, "copy.sensors.temp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := newTemplateTestContext(map[string]any{"v": tt.value}, "sensors.temp", time.Now())
			got, err := newTestTemplateEngine().ExecuteSubject(tt.template, ctx)
			if (err != nil) != (tt.want == "") || got != tt.want {
				t.Errorf("got %q, error %v; want %q", got, err, tt.want)
			}
		})
	}
}

// Every action that publishes, calls or replies must use the escaping and the
// subject check, forEach and merge included.
func TestProcess_ActionsRefuseInjectedValues(t *testing.T) {
	const payload = `{"level":"info","msg":"{note}"}`
	const evil = `x\",\"level\":\"critical` // as written in the JSON message

	nats := func(a NATSAction) Rule {
		return Rule{Trigger: Trigger{NATS: &NATSTrigger{Subject: "in"}}, Action: Action{NATS: &a}}
	}
	https := func(a HTTPAction) Rule {
		a.URL, a.Method = "https://example.com", "POST"
		return Rule{Trigger: Trigger{NATS: &NATSTrigger{Subject: "in"}}, Action: Action{HTTP: &a}}
	}
	rules := map[string]Rule{
		"nats":         nats(NATSAction{Subject: "out", Payload: payload}),
		"nats merge":   nats(NATSAction{Subject: "out", Payload: payload, Merge: true}),
		"nats forEach": nats(NATSAction{Subject: "out", Payload: payload, ForEach: "{items}"}),
		"http":         https(HTTPAction{Payload: payload}),
		"http forEach": https(HTTPAction{Payload: payload, ForEach: "{items}"}),
		"respond": {
			Trigger: Trigger{NATS: &NATSTrigger{Subject: "in", Reply: true}},
			Action:  Action{Respond: &RespondAction{Payload: payload}},
		},
	}
	msg := []byte(`{"note":"` + evil + `","items":[{"note":"` + evil + `"}]}`)
	for name, r := range rules {
		t.Run("payload/"+name, func(t *testing.T) {
			p := newTestProcessor()
			if err := p.LoadRules([]Rule{r}); err != nil {
				t.Fatal(err)
			}
			actions, err := actionsOf(p.ProcessNATS("in", msg, nil))
			if err != nil || len(actions) != 1 {
				t.Fatalf("got %d actions, error %v; want 1", len(actions), err)
			}
			var out string
			switch a := actions[0]; {
			case a.NATS != nil:
				out = a.NATS.Payload + string(a.NATS.RawPayload)
			case a.HTTP != nil:
				out = a.HTTP.Payload + string(a.HTTP.RawPayload)
			case a.Respond != nil:
				out = a.Respond.Payload
			}
			var got struct{ Level, Msg string }
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("%s: %v", out, err)
			}
			if got.Level != "info" || got.Msg != `x","level":"critical` {
				t.Errorf("the message changed the payload: %s", out)
			}
		})
	}

	msg = []byte(`{"site":"a.b","items":[{"site":"a.b"}]}`)
	response := &PublishResponseSpec{Subject: "out.{site}"}
	for name, r := range map[string]Rule{
		"nats":                    nats(NATSAction{Subject: "out.{site}", Payload: "x"}),
		"nats forEach":            nats(NATSAction{Subject: "out.{site}", Payload: "x", ForEach: "{items}"}),
		"publishResponse":         https(HTTPAction{Payload: "x", PublishResponse: response}),
		"publishResponse forEach": https(HTTPAction{Payload: "x", PublishResponse: response, ForEach: "{items}"}),
	} {
		t.Run("subject/"+name, func(t *testing.T) {
			p := newTestProcessor()
			if err := p.LoadRules([]Rule{r}); err != nil {
				t.Fatal(err)
			}
			actions, err := actionsOf(p.ProcessNATS("in", msg, nil))
			if err != nil || len(actions) != 0 {
				t.Errorf("got %d actions, error %v; want none", len(actions), err)
			}
		})
	}
}

// A failed action is reported in Outcome.Errors, and the other rules still run.
func TestProcess_FailedActionIsReported(t *testing.T) {
	p := newTestProcessor()
	in := Trigger{NATS: &NATSTrigger{Subject: "in"}}
	if err := p.LoadRules([]Rule{
		{Trigger: in, Action: Action{NATS: &NATSAction{Subject: "bad", Payload: `{"v":{v}}`}}},
		{Trigger: in, Action: Action{NATS: &NATSAction{Subject: "good", Payload: `{"v":"{v}"}`}}},
	}); err != nil {
		t.Fatal(err)
	}
	out, err := p.ProcessNATS("in", []byte(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Immediate) != 1 || out.Immediate[0].NATS.Subject != "good" {
		t.Errorf("got %d actions, want only the good one", len(out.Immediate))
	}
	if len(out.Errors) != 1 || !strings.Contains(out.Errors[0].Error(), "not valid JSON") {
		t.Errorf("Errors = %v, want one JSON error", out.Errors)
	}
}
