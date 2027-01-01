package broker

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"

	"rule-router/config"
	"rule-router/internal/logger"
	"rule-router/internal/metrics"
	"rule-router/internal/rule"
)

// fakeKeyWatcher is a controllable jetstream.KeyWatcher for unit tests.
type fakeKeyWatcher struct {
	updates chan jetstream.KeyValueEntry
	stopped atomic.Bool
}

func newFakeKeyWatcher() *fakeKeyWatcher {
	return &fakeKeyWatcher{updates: make(chan jetstream.KeyValueEntry)}
}

func (f *fakeKeyWatcher) Updates() <-chan jetstream.KeyValueEntry { return f.updates }

func (f *fakeKeyWatcher) Stop() error {
	f.stopped.Store(true)
	return nil
}

// fakeKVEntry is a minimal jetstream.KeyValueEntry for driving the watch loop.
type fakeKVEntry struct {
	key string
	op  jetstream.KeyValueOp
}

func (e fakeKVEntry) Bucket() string                  { return "test" }
func (e fakeKVEntry) Key() string                     { return e.key }
func (e fakeKVEntry) Value() []byte                   { return nil }
func (e fakeKVEntry) Revision() uint64                { return 0 }
func (e fakeKVEntry) Created() time.Time              { return time.Time{} }
func (e fakeKVEntry) Delta() uint64                   { return 0 }
func (e fakeKVEntry) Operation() jetstream.KeyValueOp { return e.op }

// sendEntry sends an entry on an unbuffered channel and fails if the watch loop
// does not consume it promptly — proving the loop is actively reading.
func sendEntry(t *testing.T, ch chan jetstream.KeyValueEntry, e jetstream.KeyValueEntry) {
	t.Helper()
	select {
	case ch <- e:
	case <-time.After(2 * time.Second):
		t.Fatal("watch loop did not consume entry within timeout")
	}
}

// TestRuleKVManagerRecreatesWatcherOnUnexpectedClose verifies that when the
// watcher's Updates() channel closes unexpectedly (while the context is alive),
// runWatch re-establishes a fresh watcher with backoff and resumes consuming.
func TestRuleKVManagerRecreatesWatcherOnUnexpectedClose(t *testing.T) {
	// Shorten backoff so the test runs fast; restore afterward.
	origBase := kvWatchRetryBaseDelay
	kvWatchRetryBaseDelay = 5 * time.Millisecond
	defer func() { kvWatchRetryBaseDelay = origBase }()

	first := newFakeKeyWatcher()
	second := newFakeKeyWatcher()

	var calls int32
	recreated := make(chan struct{}, 4)
	// Factory hands out `second` on the first recreate; any further call is an
	// error so a runaway loop surfaces instead of panicking.
	extra := []*fakeKeyWatcher{second}
	newWatcher := func(context.Context) (jetstream.KeyWatcher, error) {
		n := atomic.AddInt32(&calls, 1)
		recreated <- struct{}{}
		if int(n) <= len(extra) {
			return extra[n-1], nil
		}
		return nil, errors.New("no more watchers")
	}

	m := &RuleKVManager{
		kvBucket:     "test",
		logger:       logger.NewNop(),
		currentRules: make(map[string][]rule.Rule),
		ready:        make(chan struct{}),
		newWatcher:   newWatcher,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		m.runWatch(ctx, first)
		close(done)
	}()

	// 1. Loop is consuming from the first watcher. A delete for a key that
	//    isn't tracked is a safe no-op but proves the read happened.
	sendEntry(t, first.updates, fakeKVEntry{key: "missing", op: jetstream.KeyValueDelete})

	// 2. Simulate an unexpected close of the first watcher.
	close(first.updates)

	// 3. The loop must re-establish a watcher via the factory.
	select {
	case <-recreated:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher was not re-established after unexpected close")
	}

	// 4. The loop must now be consuming from the recreated watcher.
	sendEntry(t, second.updates, fakeKVEntry{key: "missing", op: jetstream.KeyValueDelete})

	// 5. Cancelling the context terminates the loop cleanly.
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runWatch did not exit after context cancellation")
	}

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected exactly 1 watcher re-establishment, got %d", got)
	}
}

// TestRuleKVManagerCleanShutdownNoRecreate verifies that a context cancellation
// (clean shutdown) terminates the loop without attempting any re-establishment,
// even if the watcher channel closes concurrently.
func TestRuleKVManagerCleanShutdownNoRecreate(t *testing.T) {
	origBase := kvWatchRetryBaseDelay
	kvWatchRetryBaseDelay = 5 * time.Millisecond
	defer func() { kvWatchRetryBaseDelay = origBase }()

	w := newFakeKeyWatcher()

	var calls int32
	m := &RuleKVManager{
		kvBucket:     "test",
		logger:       logger.NewNop(),
		currentRules: make(map[string][]rule.Rule),
		ready:        make(chan struct{}),
		newWatcher: func(context.Context) (jetstream.KeyWatcher, error) {
			atomic.AddInt32(&calls, 1)
			return newFakeKeyWatcher(), nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		m.runWatch(ctx, w)
	}()

	// Cancel first (clean shutdown), then close the channel. The loop must exit
	// without re-establishing.
	cancel()
	close(w.updates)

	doneCh := make(chan struct{})
	go func() { wg.Wait(); close(doneCh) }()
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("runWatch did not exit on clean shutdown")
	}

	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("expected no re-establishment on clean shutdown, got %d", got)
	}
}

// noStreamsJS is a jetstream.JetStream that lists no streams, which is all
// handleRulePut asks of it (via RefreshStreams). Any other method panics on the
// nil embedded interface, so an unexpected call surfaces.
type noStreamsJS struct{ jetstream.JetStream }

func (noStreamsJS) ListStreams(context.Context, ...jetstream.StreamListOpt) jetstream.StreamInfoLister {
	return emptyStreamLister{}
}

type emptyStreamLister struct{}

func (emptyStreamLister) Info() <-chan *jetstream.StreamInfo {
	ch := make(chan *jetstream.StreamInfo)
	close(ch)
	return ch
}

func (emptyStreamLister) Err() error { return nil }

// newScheduleTestManager returns a RuleKVManager whose puts and deletes run
// without a NATS server, and a func reporting the size of each rule set the
// schedule rebuild callback received, in order.
func newScheduleTestManager() (*RuleKVManager, func() []int) {
	log := logger.NewNop()
	b := &NATSBroker{
		ctx:            context.Background(),
		logger:         log,
		config:         &config.Config{},
		streamResolver: &StreamResolver{jetStream: noStreamsJS{}, logger: log},
	}
	m := NewRuleKVManager("rules", false, rule.NewProcessor(log), b, rule.NewLoader(log, nil).DisallowEnv(), log)

	var mu sync.Mutex
	var rebuilds []int
	m.SetScheduleRebuildFunc(func(rules []*rule.Rule) {
		mu.Lock()
		rebuilds = append(rebuilds, len(rules))
		mu.Unlock()
	})
	return m, func() []int {
		mu.Lock()
		defer mu.Unlock()
		return append([]int(nil), rebuilds...)
	}
}

const (
	scheduleRuleYAML = `
- trigger:
    schedule:
      cron: "*/5 * * * *"
  action:
    nats:
      subject: "out.tick"
      payload: "{}"
`
	httpRuleYAML = `
- trigger:
    http:
      path: "/hook"
  action:
    nats:
      subject: "out.hook"
      payload: "{}"
`
)

func assertRebuilds(t *testing.T, got []int, want ...int) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("schedule rebuilds (rule counts) = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("schedule rebuilds (rule counts) = %v, want %v", got, want)
		}
	}
}

// TestRuleKVManager_PutRemovingLastScheduleRuleRebuilds pins that a put which
// replaces a key's only schedule rule rebuilds the cron jobs with an empty
// set. The rebuild used to be skipped whenever no schedule rules remained,
// which is exactly when the removed rule's job needed stopping.
func TestRuleKVManager_PutRemovingLastScheduleRuleRebuilds(t *testing.T) {
	m, rebuilds := newScheduleTestManager()

	m.handleRulePut("jobs", []byte(scheduleRuleYAML), 1)
	assertRebuilds(t, rebuilds(), 1)

	// A key with no schedule rules, before or after, leaves cron jobs alone.
	m.handleRulePut("hooks", []byte(httpRuleYAML), 2)
	assertRebuilds(t, rebuilds(), 1)

	// The last schedule rule is overwritten by a non-schedule rule.
	m.handleRulePut("jobs", []byte(httpRuleYAML), 3)
	assertRebuilds(t, rebuilds(), 1, 0)

	if n := len(m.processor.ScheduleRules()); n != 0 {
		t.Fatalf("processor still holds %d schedule rules", n)
	}
}

// TestRuleKVManager_DeleteLastScheduleRuleRebuilds covers the delete path to
// the same end state.
func TestRuleKVManager_DeleteLastScheduleRuleRebuilds(t *testing.T) {
	m, rebuilds := newScheduleTestManager()

	m.handleRulePut("jobs", []byte(scheduleRuleYAML), 1)
	m.handleRuleDelete("jobs")
	assertRebuilds(t, rebuilds(), 1, 0)
}

// TestRuleKVManager_PutWithEnvRefKeepsPreviousRules pins that a KV rule using
// ${VAR} is rejected, not expanded, and the key keeps its previous rules.
func TestRuleKVManager_PutWithEnvRefKeepsPreviousRules(t *testing.T) {
	t.Setenv("RR_TEST_SECRET", "from-the-environment")
	m, rebuilds := newScheduleTestManager()

	m.handleRulePut("jobs", []byte(scheduleRuleYAML), 1)

	m.handleRulePut("jobs", []byte(`
- trigger:
    schedule:
      cron: "*/5 * * * *"
  action:
    nats:
      subject: "out.tick"
      payload: '{"token":"${RR_TEST_SECRET}"}'
`), 2)

	assertRebuilds(t, rebuilds(), 1)
	got := m.processor.ScheduleRules()
	if len(got) != 1 {
		t.Fatalf("processor holds %d schedule rules, want the previous 1", len(got))
	}
	if p := got[0].Action.NATS.Payload; p != "{}" {
		t.Fatalf("payload = %q, want the previous rule's %q", p, "{}")
	}
}

// TestRuleKVManager_RejectedKeyIsReported pins what the log line and the
// rules_rejected metric say about a refused key: a running router keeps its
// previous version, a restarted one has nothing, and a fix or a delete clears it.
func TestRuleKVManager_RejectedKeyIsReported(t *testing.T) {
	reg := prometheus.NewRegistry()
	met, err := metrics.NewMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}
	assertRejected := func(step string, want float64) {
		t.Helper()
		families, err := reg.Gather()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range families {
			if f.GetName() == "rules_rejected" {
				if got := f.GetMetric()[0].GetGauge().GetValue(); got != want {
					t.Errorf("%s: rules_rejected = %v, want %v", step, got, want)
				}
				return
			}
		}
		t.Fatal("rules_rejected not exported")
	}
	typo := []byte(strings.Replace(scheduleRuleYAML, "  action:", "  condtions: {operator: and}\n  action:", 1))

	m, _ := newScheduleTestManager()
	m.broker.metrics = met
	m.handleRulePut("jobs", []byte(scheduleRuleYAML), 1)
	assertRejected("valid", 0)

	m.handleRulePut("jobs", typo, 2)
	assertRejected("misspelled", 1)
	if n := len(m.processor.ScheduleRules()); n != 1 {
		t.Errorf("a running router holds %d rules, want the previous 1", n)
	}
	if got := m.reject("jobs"); got != "the previous version" {
		t.Errorf("still running = %q", got)
	}
	m.handleRulePut("jobs", []byte(scheduleRuleYAML), 3)
	assertRejected("fixed", 0)

	restarted, _ := newScheduleTestManager()
	restarted.broker.metrics = met
	restarted.handleRulePut("jobs", typo, 2)
	assertRejected("after a restart", 1)
	if n := len(restarted.processor.ScheduleRules()); n != 0 {
		t.Errorf("a restarted router runs %d rules from a refused key", n)
	}
	if got := restarted.reject("jobs"); got != "nothing" {
		t.Errorf("still running = %q", got)
	}
	restarted.handleRuleDelete("jobs")
	assertRejected("deleted", 0)
}

// TestRuleKVManager_PutStopsUnusedSubscriptions pins that editing a rule's
// trigger subject stops the old subscription, unless another key still uses it.
// Only a delete used to, so an edited rule left its consumer discarding messages.
func TestRuleKVManager_PutStopsUnusedSubscriptions(t *testing.T) {
	m, _ := newScheduleTestManager()
	on := func(subject string) rule.Rule {
		return rule.Rule{Trigger: rule.Trigger{NATS: &rule.NATSTrigger{Subject: subject}}}
	}
	m.currentRules["edited"] = []rule.Rule{on("only.here"), on("shared")}
	m.currentRules["other"] = []rule.Rule{on("shared")}
	sm := NewSubscriptionManager(nil, nil, m.processor, logger.NewNop(), nil, &config.ConsumerConfig{}, &config.PublishConfig{})
	sm.subscriptions["only.here"] = &Subscription{Subject: "only.here"}
	sm.subscriptions["shared"] = &Subscription{Subject: "shared"}
	m.broker.subscriptionMgr = sm

	m.handleRulePut("edited", []byte(httpRuleYAML), 2)

	if _, ok := sm.subscriptions["only.here"]; ok {
		t.Error("subscription for a subject no rule uses is still running")
	}
	if _, ok := sm.subscriptions["shared"]; !ok {
		t.Error("subscription another key still uses was stopped")
	}
}
