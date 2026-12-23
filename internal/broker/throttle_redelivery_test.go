package broker

import (
	"context"
	"errors"
	"testing"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"rule-router/config"
	"rule-router/internal/logger"
	"rule-router/internal/rule"
)

type fakeMsg struct{ jetstream.Msg }

func (fakeMsg) Subject() string      { return "alerts.fire" }
func (fakeMsg) Data() []byte         { return []byte(`{}`) }
func (fakeMsg) Headers() nats.Header { return nil }
func (fakeMsg) Metadata() (*jetstream.MsgMetadata, error) {
	return nil, errors.New("no metadata")
}

// flakyHTTP fails its first call and succeeds after that.
type flakyHTTP struct{ calls int }

func (f *flakyHTTP) ExecuteHTTPAction(context.Context, *rule.HTTPAction) error {
	f.calls++
	if f.calls == 1 {
		return errors.New("503")
	}
	return nil
}

// A leading throttle used to suppress the redelivery of the very message whose
// action had failed, so the alert was acked without ever being sent.
func TestProcessMessage_FailedActionReleasesThrottle(t *testing.T) {
	throttle := &rule.ThrottleConfig{Window: "1h"}
	tests := map[string]rule.Rule{
		"action throttle": {
			Trigger: rule.Trigger{NATS: &rule.NATSTrigger{Subject: "alerts.fire"}},
			Action:  rule.Action{HTTP: &rule.HTTPAction{URL: "http://x", Method: "POST", Throttle: throttle}},
		},
		"trigger throttle": {
			Trigger: rule.Trigger{NATS: &rule.NATSTrigger{Subject: "alerts.fire", Throttle: throttle}},
			Action:  rule.Action{HTTP: &rule.HTTPAction{URL: "http://x", Method: "POST"}},
		},
	}
	for name, r := range tests {
		t.Run(name, func(t *testing.T) {
			p := rule.NewProcessor(logger.NewNop())
			if err := p.LoadRules([]rule.Rule{r}); err != nil {
				t.Fatal(err)
			}
			sm := NewSubscriptionManager(nil, nil, p, logger.NewNop(), nil, &config.ConsumerConfig{}, &config.PublishConfig{})
			exec := &flakyHTTP{}
			sm.SetHTTPExecutor(exec)

			deliver := func() error { return sm.processMessage(context.Background(), fakeMsg{}, "alerts.fire") }
			if err := deliver(); err == nil {
				t.Fatal("first delivery should fail")
			}
			if err := deliver(); err != nil {
				t.Fatalf("redelivery: %v", err)
			}
			if exec.calls != 2 {
				t.Fatalf("action ran %d times, want 2: the redelivery was suppressed", exec.calls)
			}
			// It has succeeded now, so the window holds.
			if err := deliver(); err != nil || exec.calls != 2 {
				t.Fatalf("throttle should suppress after a success: calls=%d err=%v", exec.calls, err)
			}
		})
	}
}
