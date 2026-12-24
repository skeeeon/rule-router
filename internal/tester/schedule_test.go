package tester

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rule-router/internal/logger"
)

const scheduleRule = `
- trigger: { schedule: { cron: "0 * * * *" } }
  conditions:
    operator: and
    items: [ { field: "{@time.hour}", operator: gte, value: 6 } ]
  action: { nats: { subject: "site.wake", payload: '{"hour": {@time.hour}}' } }
`

// TestSchedule_ScaffoldedSuiteRuns pins that a schedule rule can be tested: the
// suite scaffold writes used to fail with "no mock trigger specified".
func TestSchedule_ScaffoldedSuiteRuns(t *testing.T) {
	dir := t.TempDir()
	rulePath := filepath.Join(dir, "wake.yaml")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(rulePath, scheduleRule)

	tr := New(logger.NewNop(), false, 0)
	tr.Quiet = true
	if err := tr.Scaffold(rulePath, false); err != nil {
		t.Fatal(err)
	}
	suite := filepath.Join(dir, "wake_test")
	write(filepath.Join(suite, "match_1_output.json"), `{"subject": "site.wake", "payload": {"hour": 7}}`)

	for mockTime, want := range map[string]int{"2026-01-05T07:00:00Z": 1, "2026-01-05T02:00:00Z": 0} {
		write(filepath.Join(suite, "_test_config.json"), `{"mockTrigger": {}, "mockTime": "`+mockTime+`"}`)
		summary, err := tr.RunBatchTest(dir)
		if err != nil {
			t.Fatal(err)
		}
		if summary.Total != 1 || summary.Passed != want {
			t.Errorf("at %s: %+v, want %d passed", mockTime, summary, want)
		}
	}
}

// TestLint_CatchesSilentMistakes pins that lint fails on a misspelled key, which
// the loader ignores.
func TestLint_CatchesSilentMistakes(t *testing.T) {
	dir := t.TempDir()
	bad := strings.Replace(scheduleRule, "conditions:", "condtions:", 1)
	if err := os.WriteFile(filepath.Join(dir, "r.yaml"), []byte(bad), 0644); err != nil {
		t.Fatal(err)
	}
	if err := New(logger.NewNop(), false, 0).Lint(dir); err == nil {
		t.Fatal("lint passed a rule whose conditions are misspelled")
	}
}
