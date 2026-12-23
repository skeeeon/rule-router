package rule

import (
	"encoding/base64"
	"testing"

	"github.com/nats-io/nkeys"
)

// A KV key must mean the same thing in a condition as in a payload. Conditions
// once had their own resolver that knew only message fields, @subject and
// @time, so a signer lookup never matched and its not_exists always did.
func TestKVKey_ConditionsMatchTemplates(t *testing.T) {
	kp, err := nkeys.CreateUser()
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := kp.PublicKey()
	body := []byte(`{"type":"known","id":"known"}`)
	sig, _ := kp.Sign(body)
	headers := map[string]string{
		"Nats-Public-Key": pub,
		"Nats-Signature":  base64.StdEncoding.EncodeToString(sig),
		"X-User":          "known",
	}
	active := map[string]any{"active": true}
	kv := setupTestProcessorWithKV(map[string]map[string]any{"acl": {pub: active, "known": active}}).kvContext

	for _, key := range []string{"{id}", "{@subject.1}", "{@msg.type}", "{@header.X-User}", "{@signature.pubkey}"} {
		t.Run(key, func(t *testing.T) {
			field := "{@kv.acl." + key + ":active}"
			fires := func(op string, value any) []*Action {
				p := newTestProcessor(WithKVContext(kv),
					WithSignatureVerification(NewSignatureVerification(true, "Nats-Public-Key", "Nats-Signature")))
				if err := p.LoadRules([]Rule{{
					Trigger:    Trigger{NATS: &NATSTrigger{Subject: "a.known"}},
					Conditions: &Conditions{Operator: "and", Items: []Condition{{Field: field, Operator: op, Value: value}}},
					Action:     Action{NATS: &NATSAction{Subject: "out", Payload: field}},
				}}); err != nil {
					t.Fatal(err)
				}
				actions, err := actionsOf(p.ProcessNATS("a.known", body, headers))
				if err != nil {
					t.Fatal(err)
				}
				return actions
			}
			got := fires("eq", true)
			if len(got) != 1 {
				t.Fatalf("eq true: %d actions, want 1", len(got))
			}
			if got[0].NATS.Payload != "true" {
				t.Errorf("payload = %q, want true", got[0].NATS.Payload)
			}
			if n := len(fires("not_exists", nil)); n != 0 {
				t.Errorf("not_exists fired for a key that exists")
			}
		})
	}
}

// Text from the message is data: a sender must not be able to have it expanded.
func TestTemplate_MessageValuesAreNotTemplates(t *testing.T) {
	ctx := newKVTemplateTestContext(
		map[string]any{"id": "{other}", "other": "bob"},
		map[string]map[string]any{"c": {"bob": map[string]any{"tier": "gold"}}})
	got, err := newTestTemplateEngine().Execute("[{@kv.c.{id}:tier}] [{id}]", ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[] [{other}]"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Each trigger subject has its own subscription, so a message covered by two of
// them arrives twice; every rule must still fire once.
func TestProcessForSubscription_OverlappingFileRulesFireOnce(t *testing.T) {
	for _, mode := range []string{ModeJetStream, ModeCore} {
		t.Run(mode, func(t *testing.T) {
			p := newTestProcessor()
			if err := p.LoadRules([]Rule{
				{Trigger: Trigger{NATS: &NATSTrigger{Subject: "s.>", Mode: mode}}, Action: Action{NATS: &NATSAction{Subject: "out.wild", Payload: "{}"}}},
				{Trigger: Trigger{NATS: &NATSTrigger{Subject: "s.a", Mode: mode}}, Action: Action{NATS: &NATSAction{Subject: "out.exact", Payload: "{}"}}},
			}); err != nil {
				t.Fatal(err)
			}
			for sub, want := range map[string]string{"s.>": "out.wild", "s.a": "out.exact"} {
				actions, err := actionsOf(p.ProcessForSubscription(sub, "s.a", []byte(`{}`), nil, nil))
				if err != nil {
					t.Fatal(err)
				}
				assertActionSubjects(t, actions, want)
			}
		})
	}
}
