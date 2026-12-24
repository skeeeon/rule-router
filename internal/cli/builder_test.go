package cli

import (
	"errors"
	"testing"

	"rule-router/internal/logger"
	"rule-router/internal/rule"
)

// script answers the builder's questions in order. An empty answer takes the
// default, as pressing Enter does.
type script struct{ answers []string }

func (s *script) Ask(string) (string, error) {
	if len(s.answers) == 0 {
		return "", errors.New("the builder asked more questions than the script answers")
	}
	a := s.answers[0]
	s.answers = s.answers[1:]
	return a, nil
}

func (s *script) AskWithDefault(q, def string) (string, error) {
	a, err := s.Ask(q)
	if a == "" {
		a = def
	}
	return a, err
}

func (s *script) Confirm(q string) (bool, error) {
	a, err := s.Ask(q)
	return a == "y", err
}

func (s *script) Select(q string, _ []string) (int, error) {
	a, err := s.Ask(q)
	if err != nil {
		return 0, err
	}
	return int(a[0] - '1'), nil
}

// build runs one scripted session and requires a file that both the loader and
// the strict check accept.
func build(t *testing.T, answers ...string) rule.Rule {
	t.Helper()
	s := &script{answers: append(answers, "")} // "add another rule?" -> no
	out, err := NewRuleBuilder(s).BuildRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.answers) != 0 {
		t.Fatalf("answers never asked for: %q", s.answers)
	}
	rules, err := rule.NewLoader(logger.NewNop(), nil).ParseAndValidateYAML(out, "wizard")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := rule.CheckStrict(out); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return rules[0]
}

func TestBuilder_NATSToNATS(t *testing.T) {
	r := build(t, "Hot rooms",
		"1", "sensors.>", "", "", "y", "1s", "{@subject.1}", // NATS trigger, throttled
		"y", "", // conditions, "and"
		"state", "y", "in", "active, 3, \"007\"", // braces offered, list
		"{ts}", "recent", "300", "5m", // a bare number is asked again
		"", "", // end of conditions, no group
		"1", "2", "{items}", "", // NATS action, forEach, no filter
		"alerts.{id}", "core", "",
		"3", `{"room": "{id}"}`, "y", "X-Source: rules", "", // merge, one header
		"y", "10s", "2", "", // trailing throttle
	)
	items := r.Conditions.Items
	if items[0].Field != "{state}" || len(items[0].Value.([]any)) != 3 || items[0].Value.([]any)[2] != "007" {
		t.Errorf("in condition = %+v", items[0])
	}
	if items[1].Value != "5m" {
		t.Errorf("recent value = %v, want 5m", items[1].Value)
	}
	a := r.Action.NATS
	if r.Trigger.NATS.Throttle == nil || !a.Throttle.IsTrailing() || !a.Merge || a.Mode != "core" ||
		a.ForEach != "{items}" || a.Headers["X-Source"] != "rules" {
		t.Errorf("trigger = %+v, action = %+v", r.Trigger.NATS, a)
	}
}

func TestBuilder_HTTPActionAndRespond(t *testing.T) {
	r := build(t, "", "3", "@hourly", "UTC", "", // schedule, no conditions
		"2", "1", "get", "https://api.example.com/status", // HTTP action
		"1", "", "", // default payload, no headers
		"5", "", "1m", "y", "poll.status", "", // retry, publishResponse, no throttle
	)
	a := r.Action.HTTP
	if a.Method != "GET" || a.Retry.MaxAttempts != 5 || a.Retry.MaxDelay != "1m" || a.PublishResponse.Subject != "poll.status" {
		t.Errorf("action = %+v", a)
	}

	r = build(t, "", "2", "/orders/*", "post", "", "", "", // HTTP trigger, no HMAC, no throttle, no conditions
		"3", "201", "2", "", // respond, passthrough
	)
	if r.Action.Respond.StatusCode != 201 || !r.Action.Respond.Passthrough {
		t.Errorf("respond = %+v", r.Action.Respond)
	}
}
