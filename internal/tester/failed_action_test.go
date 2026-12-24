package tester

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rule-router/internal/logger"
	"rule-router/internal/rule"
)

// A rule that matched but could not build its action must not read as "no match".
func TestRunSingleTestCase_FailedAction(t *testing.T) {
	dir := t.TempDir()
	rulePath := filepath.Join(dir, "rules.yaml")
	msgPath := filepath.Join(dir, "match_1.json")
	for path, content := range map[string]string{
		rulePath: `
- trigger:
    nats:
      subject: in
  action:
    nats:
      subject: out
      payload: '{"v":{v}}'
`,
		msgPath: `{}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	config := &Config{}
	config.MockTrigger.NATS = &rule.NATSTrigger{Subject: "in"}
	processor, err := setupTestProcessor(rulePath, -1, nil, config, false)
	if err != nil {
		t.Fatal(err)
	}
	result := New(logger.NewNop(), false, 1).runSingleTestCase(processor, msgPath, config)
	if result.Passed || !strings.Contains(result.Error, "not valid JSON") {
		t.Errorf("passed=%v error=%q, want the payload error", result.Passed, result.Error)
	}
}
