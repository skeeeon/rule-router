// Package tester is the shared rule-evaluation harness behind `rule-cli check`
// and the browser rule tester.
//
// It feeds a sample trigger through the real rule engine and reports what the
// rules would do, so both surfaces exercise the same evaluation path the daemon
// uses rather than a reimplementation of it. Nothing here performs a side
// effect: actions are described, never published.
package tester

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/textproto"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
	"rule-router/internal/logger"
	"rule-router/internal/rule"
)

// Tester holds the configuration and logic for the rule-tester utility.
type Tester struct {
	Logger          *logger.Logger
	Verbose         bool
	ParallelWorkers int
	// Quiet suppresses per-test progress output on stdout. Set it when the
	// caller emits machine-readable output (e.g. `test --output json`) that
	// progress lines would corrupt.
	Quiet bool
}

// New creates a new Tester instance.
func New(log *logger.Logger, verbose bool, parallel int) *Tester {
	return &Tester{
		Logger:          log,
		Verbose:         verbose,
		ParallelWorkers: parallel,
	}
}

// Lint runs the linter mode. It validates the syntax of all rule files in a directory.
func (t *Tester) Lint(rulesDir string) error {
	fmt.Printf("▶ LINTING rules in %s\n\n", rulesDir)
	var failed bool

	// Use the official loader which contains all validation logic
	loader := rule.NewLoader(t.Logger, nil) // KV buckets not needed for linting

	err := filepath.Walk(rulesDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && strings.HasSuffix(info.Name(), "_test") {
			return filepath.SkipDir
		}
		if info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".yaml" && ext != ".yml" {
			return nil
		}
		_, err = loader.LoadFromFile(path)
		if err == nil {
			err = checkStrictFile(path)
		}
		if err != nil {
			fmt.Printf("✖ FAIL: %s\n  Error: %v\n", path, err)
			failed = true
		} else {
			fmt.Printf("✓ PASS: %s\n", path)
		}
		return nil
	})

	if err != nil {
		return fmt.Errorf("walk error: %w", err)
	}
	if failed {
		return errors.New("linting failed")
	}
	fmt.Println("\nLinting complete. All files are valid.")
	return nil
}

// checkStrictFile runs the checks the loader leaves out; see rule.CheckStrict.
func checkStrictFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return rule.CheckStrict(data)
}

// Scaffold runs the scaffold mode, generating a test directory for a rule file.
// Supports both single-rule and multi-rule YAML files.
func (t *Tester) Scaffold(rulePath string, noOverwrite bool) error {
	if !strings.HasSuffix(rulePath, ".yaml") && !strings.HasSuffix(rulePath, ".yml") {
		return errors.New("--scaffold requires a path to a .yaml rule file")
	}

	testDir := strings.TrimSuffix(rulePath, filepath.Ext(rulePath)) + "_test"

	if _, err := os.Stat(testDir); !os.IsNotExist(err) {
		if noOverwrite {
			return fmt.Errorf("test directory already exists: %s (use without --no-overwrite to proceed)", testDir)
		}
		fmt.Printf("⚠️  Test directory already exists: %s\n", testDir)
		fmt.Printf("   Overwrite? (y/N): ")
		var response string
		fmt.Scanln(&response)
		if strings.ToLower(strings.TrimSpace(response)) != "y" {
			fmt.Println("Cancelled.")
			return nil
		}
	}

	if err := os.MkdirAll(testDir, 0755); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", testDir, err)
	}

	rules, err := loadSingleRuleFile(rulePath)
	if err != nil || len(rules) == 0 {
		return fmt.Errorf("could not load rule file to determine trigger type: %w", err)
	}

	if len(rules) == 1 {
		// Single-rule file: flat layout (existing behavior)
		return t.scaffoldSingleRule(testDir, &rules[0])
	}

	// Multi-rule file: create _rule_N/ subdirectories
	fmt.Printf("Found %d rules in %s\n\n", len(rules), rulePath)
	for i := range rules {
		fmt.Printf("--- Rule %d: %s ---\n", i, describeTrigger(&rules[i]))
		ruleSubDir := filepath.Join(testDir, fmt.Sprintf("_rule_%d", i))
		if err := os.MkdirAll(ruleSubDir, 0755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", ruleSubDir, err)
		}
		if err := t.scaffoldSingleRule(ruleSubDir, &rules[i]); err != nil {
			return err
		}
		fmt.Println()
	}

	fmt.Printf("✓ Scaffolded %d rule test directories under: %s\n", len(rules), testDir)
	fmt.Println("\nNext steps:")
	fmt.Println("  1. Edit the JSON files in each _rule_N/ directory with your test data")
	fmt.Println("  2. Run: rule-cli test --rules ./rules")
	return nil
}

// scaffoldSingleRule generates test files for a single rule in the given directory.
func (t *Tester) scaffoldSingleRule(testDir string, r *rule.Rule) error {
	// Create a test config based on the rule's trigger type
	testConfig := Config{
		MockTime: time.Now().Format(time.RFC3339),
		Headers:  make(map[string]string),
	}

	if r.Trigger.NATS != nil {
		testConfig.MockTrigger.NATS = r.Trigger.NATS
	} else if r.Trigger.HTTP != nil {
		testConfig.MockTrigger.HTTP = r.Trigger.HTTP
		// Seed Content-Type so the body decoder is discoverable in the file the
		// user actually edits. This is the engine default, so it changes no
		// behavior; swapping it for application/x-www-form-urlencoded switches
		// the message file from JSON to a URL-encoded form body. "query" is not
		// seeded — an empty map is dropped by omitempty, and a placeholder
		// parameter would silently change what the rule evaluates against.
		testConfig.Headers["Content-Type"] = "application/json"
	}

	configBytes, _ := json.MarshalIndent(testConfig, "", "  ")
	writeOrWarn(filepath.Join(testDir, "_test_config.json"), configBytes)

	// Analyze rule features to generate appropriate examples
	features := analyzeRuleFeatures(r)

	fmt.Printf("📋 Rule Analysis:\n")
	if features.UsesForEach {
		fmt.Printf("   ✓ ForEach operation detected: %s\n", features.ForEachField)
	}
	if features.HasVariableComparisons {
		fmt.Printf("   ✓ Variable-to-variable comparisons detected\n")
	}
	if features.HasKVLookups {
		fmt.Printf("   ✓ KV store lookups detected\n")
	}
	if features.HasTimeConditions {
		fmt.Printf("   ✓ Time-based conditions detected\n")
	}
	if features.HasArrayOperators {
		fmt.Printf("   ✓ Array operators (any/all/none) detected\n")
	}
	if features.HasExistenceChecks {
		fmt.Printf("   ✓ Existence checks (exists/not_exists) detected\n")
	}
	fmt.Println()

	// Generate examples based on detected features
	if r.Trigger.Schedule != nil {
		generateScheduleExample(testDir)
	} else if features.UsesForEach {
		t.generateForEachExamples(testDir, features.ForEachField, r, features)
	} else if features.HasVariableComparisons || features.HasKVLookups {
		t.generateVariableComparisonExamples(testDir, r, features)
	} else {
		// Standard single-object examples
		t.generateBasicExamples(testDir, r, features)
	}

	// Generate mock KV data if needed
	if features.HasKVLookups {
		t.generateMockKVData(testDir, features.KVBuckets)
	}

	// Show directory structure
	fmt.Printf("✓ Scaffolded test directory at: %s\n\n", testDir)
	fmt.Println("Generated files:")
	fmt.Println("  ├── _test_config.json        (mock trigger, time, headers, query)")
	if r.Trigger.Schedule != nil {
		fmt.Println("  ├── match_1.json             (empty: a schedule has no message)")
	} else {
		fmt.Println("  ├── match_1.json             (example matching input)")
		fmt.Println("  ├── not_match_1.json         (example non-matching input)")
	}
	if features.UsesForEach {
		fmt.Println("  ├── not_match_2_empty_array.json  (empty array edge case)")
	}
	fmt.Println("  ├── match_1_output.json      (expected action output - EDIT THIS!)")
	if features.HasKVLookups {
		fmt.Println("  ├── mock_kv_data.json        (mock KV store data)")
	}
	fmt.Println("  └── README.md                (test instructions)")

	// Provide helpful tips based on features
	t.printScaffoldTips(features)

	return nil
}

// RuleFeatures holds analysis results about what features a rule uses
type RuleFeatures struct {
	UsesForEach            bool
	ForEachField           string
	HasVariableComparisons bool
	HasKVLookups           bool
	HasTimeConditions      bool
	HasArrayOperators      bool
	HasExistenceChecks     bool
	ExistenceFields        []string
	IsHTTPTrigger          bool
	KVBuckets              []string
	ComparisonFields       []string
}

// analyzeRuleFeatures performs comprehensive analysis of rule features
func analyzeRuleFeatures(r *rule.Rule) RuleFeatures {
	features := RuleFeatures{
		KVBuckets:        make([]string, 0),
		ComparisonFields: make([]string, 0),
		ExistenceFields:  make([]string, 0),
	}

	// Check for forEach
	if r.Action.NATS != nil && r.Action.NATS.ForEach != "" {
		features.UsesForEach = true
		features.ForEachField = r.Action.NATS.ForEach
	} else if r.Action.HTTP != nil && r.Action.HTTP.ForEach != "" {
		features.UsesForEach = true
		features.ForEachField = r.Action.HTTP.ForEach
	}

	features.IsHTTPTrigger = r.Trigger.HTTP != nil

	// Analyze conditions
	if r.Conditions != nil {
		analyzeConditions(r.Conditions, &features)
	}

	return features
}

// analyzeConditions recursively analyzes condition features
func analyzeConditions(conds *rule.Conditions, features *RuleFeatures) {
	for _, item := range conds.Items {
		// Check for array operators
		if item.Operator == "any" || item.Operator == "all" || item.Operator == "none" {
			features.HasArrayOperators = true
			if item.Conditions != nil {
				analyzeConditions(item.Conditions, features)
			}
			continue
		}

		if item.Operator == "exists" || item.Operator == "not_exists" {
			features.HasExistenceChecks = true
			features.ExistenceFields = appendUnique(features.ExistenceFields, item.Field)
		}

		// Check for time-based conditions
		if strings.Contains(item.Field, "@time") || strings.Contains(item.Field, "@day") || strings.Contains(item.Field, "@date") {
			features.HasTimeConditions = true
		}

		// Check for KV lookups in field
		if strings.Contains(item.Field, "@kv.") {
			features.HasKVLookups = true
			if bucket := extractKVBucket(item.Field); bucket != "" {
				features.KVBuckets = appendUnique(features.KVBuckets, bucket)
			}
		}

		// Check for variable comparisons (value is a template)
		if valueStr, ok := item.Value.(string); ok {
			if strings.HasPrefix(valueStr, "{") && strings.HasSuffix(valueStr, "}") {
				features.HasVariableComparisons = true
				features.ComparisonFields = appendUnique(features.ComparisonFields, item.Field)

				// Check for KV lookups in value
				if strings.Contains(valueStr, "@kv.") {
					features.HasKVLookups = true
					if bucket := extractKVBucket(valueStr); bucket != "" {
						features.KVBuckets = appendUnique(features.KVBuckets, bucket)
					}
				}
			}
		}
	}

	// Recurse into nested groups
	for _, group := range conds.Groups {
		analyzeConditions(&group, features)
	}
}

// extractKVBucket extracts bucket name from a KV field reference
func extractKVBucket(field string) string {
	// Look for @kv.bucket.key pattern
	if !strings.Contains(field, "@kv.") {
		return ""
	}

	start := strings.Index(field, "@kv.")
	if start == -1 {
		return ""
	}

	remainder := field[start+4:] // Skip "@kv."
	parts := strings.SplitN(remainder, ".", 2)
	if len(parts) > 0 {
		return parts[0]
	}

	return ""
}

// appendUnique adds item to slice if not already present
func appendUnique(slice []string, item string) []string {
	for _, existing := range slice {
		if existing == item {
			return slice
		}
	}
	return append(slice, item)
}

// detectForEach checks if a rule uses forEach and returns the field path
func detectForEach(r *rule.Rule) (bool, string) {
	if r.Action.NATS != nil && r.Action.NATS.ForEach != "" {
		return true, r.Action.NATS.ForEach
	}
	if r.Action.HTTP != nil && r.Action.HTTP.ForEach != "" {
		return true, r.Action.HTTP.ForEach
	}
	return false, ""
}

// detectVariableComparisons checks if a rule uses variable-to-variable comparisons
func detectVariableComparisons(r *rule.Rule) bool {
	if r.Conditions == nil {
		return false
	}
	return hasVariableComparisonsRecursive(r.Conditions)
}

// hasVariableComparisonsRecursive checks conditions recursively for variable comparisons
func hasVariableComparisonsRecursive(conds *rule.Conditions) bool {
	for _, item := range conds.Items {
		// Check if value is a template variable (not a literal)
		if valueStr, ok := item.Value.(string); ok {
			if strings.HasPrefix(valueStr, "{") && strings.HasSuffix(valueStr, "}") {
				return true
			}
		}

		// Check nested conditions (for array operators)
		if item.Conditions != nil {
			if hasVariableComparisonsRecursive(item.Conditions) {
				return true
			}
		}
	}

	// Check nested groups
	for _, group := range conds.Groups {
		if hasVariableComparisonsRecursive(&group) {
			return true
		}
	}

	return false
}

// generateScheduleExample writes the one test case a schedule rule can have per
// directory. The rule reads no message, so the file is a name for the expected
// result; mockTime and mock_kv_data.json are what decide it.
func generateScheduleExample(testDir string) {
	writeOrWarn(filepath.Join(testDir, "match_1.json"), []byte("{}\n"))
	writeOrWarn(filepath.Join(testDir, "README.md"), []byte(`# Test Suite

This rule runs on a schedule, so it has no input message.

- **match_1.json**: fires the rule once and expects it to match. Its content is
  not read. Rename it to not_match_1.json if the rule should not match.
- **_test_config.json**: set "mockTime" to the moment to test. Conditions on
  {@time...}, {@day...} and {@date...} read it.
- **match_1_output.json** (optional): the expected action.
`))
}

// generateBasicExamples creates simple test examples
func (t *Tester) generateBasicExamples(testDir string, r *rule.Rule, features RuleFeatures) {
	// Create basic match example
	matchExample := map[string]any{
		"field":     "value",
		"status":    "active",
		"timestamp": "2025-01-15T10:30:00Z",
	}

	matchBytes, _ := json.MarshalIndent(matchExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "match_1.json"), matchBytes)

	// Create basic non-match example
	notMatchExample := map[string]any{
		"field":     "other",
		"status":    "inactive",
		"timestamp": "2025-01-15T10:30:00Z",
	}

	notMatchBytes, _ := json.MarshalIndent(notMatchExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "not_match_1.json"), notMatchBytes)

	// Generate README
	readme := `# Test Suite

This is a basic rule test suite. Update the example files to match your rule's conditions.

## Test Files

- **match_1.json**: Should match the rule conditions
- **not_match_1.json**: Should NOT match the rule conditions

## Tips

1. Update field values to match your actual conditions
2. Add match_1_output.json to validate the generated action
3. Create additional test cases for edge cases

## Template Syntax

This rule uses {braces} template syntax:
- All condition fields use {braces}: {temperature}, {@time.hour}
- Template variables use {braces}: {field}
- Compare against another variable: field: "{a}" value: "{b}"
`

	writeOrWarn(filepath.Join(testDir, "README.md"), []byte(readme))
}

// generateForEachExamples creates example test files for forEach rules
func (t *Tester) generateForEachExamples(testDir, forEachField string, r *rule.Rule, features RuleFeatures) {
	// Extract field name from {braces} if present
	fieldName := forEachField
	if strings.HasPrefix(forEachField, "{") && strings.HasSuffix(forEachField, "}") {
		fieldName = forEachField[1 : len(forEachField)-1]
	}

	// Create example match case with array
	matchExample := map[string]any{
		"timestamp": "2025-01-15T10:30:00Z",
		"batch_id":  "batch-001",
	}

	// Build realistic array data
	arrayData := []any{
		map[string]any{
			"id":     "item-1",
			"status": "active",
			"value":  100,
			"type":   "CRITICAL",
		},
		map[string]any{
			"id":     "item-2",
			"status": "active",
			"value":  200,
			"type":   "CRITICAL",
		},
		map[string]any{
			"id":     "item-3",
			"status": "inactive",
			"value":  150,
			"type":   "INFO",
		},
	}

	// Handle nested paths in forEach field (e.g., "data.items")
	if strings.Contains(fieldName, ".") {
		parts := strings.Split(fieldName, ".")
		current := matchExample
		for i := 0; i < len(parts)-1; i++ {
			newLevel := make(map[string]any)
			current[parts[i]] = newLevel
			current = newLevel
		}
		current[parts[len(parts)-1]] = arrayData
	} else {
		matchExample[fieldName] = arrayData
	}

	matchBytes, _ := json.MarshalIndent(matchExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "match_1.json"), matchBytes)

	// Create example output file (array of expected actions)
	var outputExample []ExpectedOutput

	if r.Action.NATS != nil {
		// Generate 2 expected NATS actions (assuming filter matches first 2 items)
		outputExample = []ExpectedOutput{
			{
				Subject: "example.item-1",
				Payload: json.RawMessage(`{"id":"item-1","status":"active","value":100,"type":"CRITICAL"}`),
			},
			{
				Subject: "example.item-2",
				Payload: json.RawMessage(`{"id":"item-2","status":"active","value":200,"type":"CRITICAL"}`),
			},
		}
	} else if r.Action.HTTP != nil {
		// Generate 2 expected HTTP actions
		outputExample = []ExpectedOutput{
			{
				URL:     "https://api.example.com/items/item-1",
				Method:  "POST",
				Payload: json.RawMessage(`{"id":"item-1","status":"active","value":100,"type":"CRITICAL"}`),
			},
			{
				URL:     "https://api.example.com/items/item-2",
				Method:  "POST",
				Payload: json.RawMessage(`{"id":"item-2","status":"active","value":200,"type":"CRITICAL"}`),
			},
		}
	}

	outputBytes, _ := json.MarshalIndent(outputExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "match_1_output.json"), outputBytes)

	// Create example non-match case (elements that don't pass filter)
	notMatchExample := map[string]any{
		"timestamp": "2025-01-15T10:30:00Z",
		"batch_id":  "batch-002",
	}

	notMatchArray := []any{
		map[string]any{
			"id":     "item-99",
			"status": "inactive",
			"value":  50,
			"type":   "INFO",
		},
	}

	if strings.Contains(fieldName, ".") {
		parts := strings.Split(fieldName, ".")
		current := notMatchExample
		for i := 0; i < len(parts)-1; i++ {
			newLevel := make(map[string]any)
			current[parts[i]] = newLevel
			current = newLevel
		}
		current[parts[len(parts)-1]] = notMatchArray
	} else {
		notMatchExample[fieldName] = notMatchArray
	}

	notMatchBytes, _ := json.MarshalIndent(notMatchExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "not_match_1.json"), notMatchBytes)

	// Create additional example with empty array
	emptyArrayExample := map[string]any{
		"timestamp": "2025-01-15T10:30:00Z",
		"batch_id":  "batch-003",
	}

	if strings.Contains(fieldName, ".") {
		parts := strings.Split(fieldName, ".")
		current := emptyArrayExample
		for i := 0; i < len(parts)-1; i++ {
			newLevel := make(map[string]any)
			current[parts[i]] = newLevel
			current = newLevel
		}
		current[parts[len(parts)-1]] = []any{}
	} else {
		emptyArrayExample[fieldName] = []any{}
	}

	emptyBytes, _ := json.MarshalIndent(emptyArrayExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "not_match_2_empty_array.json"), emptyBytes)

	// Generate comprehensive README
	readme := fmt.Sprintf(`# Test Suite for Rule with forEach

This rule uses forEach on the field: %s

## Test Files

### match_1.json
- Contains an array with 3 items
- First 2 items should match the filter conditions
- Expected to generate 2 actions (see match_1_output.json)

### match_1_output.json
- Array of expected actions
- Each element represents one expected action from the forEach iteration
- Update this based on your actual rule's subject/URL and payload templates

### not_match_1.json
- Contains items that don't match the filter conditions
- Expected to generate 0 actions

### not_match_2_empty_array.json
- Contains an empty array
- Expected to generate 0 actions

## Tips

1. Update the field values to match your actual conditions
2. If your rule has a filter, ensure test data reflects what should/shouldn't pass
3. The output file should match the EXACT subject/URL and payload your rule generates
4. Add more test cases for edge cases specific to your rule

## Template Syntax

This rule uses {braces} template syntax:
- **Condition fields**: {field}
- **ForEach fields**: {arrayField}
- **Template variables**: {variable}
- **All references consistently use {braces}**

## ForEach Context

Remember the scope rules:
- **{field}** → Current array element field
- **{@msg.field}** → Root message field (explicit access)
- **{@time.hour}** → System variables work in both scopes

Example:
`+"```yaml"+`
forEach: "{readings}"
filter:
  items:
    - field: "{value}"          # Element field
      operator: gt
      value: "{@msg.threshold}" # Root message field
`+"```"+`
`, forEachField)

	writeOrWarn(filepath.Join(testDir, "README.md"), []byte(readme))
}

// generateVariableComparisonExamples creates examples for rules with variable-to-variable comparisons
func (t *Tester) generateVariableComparisonExamples(testDir string, r *rule.Rule, features RuleFeatures) {
	// Create example with both fields present (should match)
	matchExample := map[string]any{
		"temperature": 105,
		"threshold":   100,
		"sensor_id":   "sensor-001",
		"timestamp":   "2025-01-15T10:30:00Z",
	}

	matchBytes, _ := json.MarshalIndent(matchExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "match_1_above_threshold.json"), matchBytes)

	// Create example where comparison fails (below threshold)
	notMatchExample := map[string]any{
		"temperature": 95,
		"threshold":   100,
		"sensor_id":   "sensor-001",
		"timestamp":   "2025-01-15T10:30:00Z",
	}

	notMatchBytes, _ := json.MarshalIndent(notMatchExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "not_match_1_below_threshold.json"), notMatchBytes)

	// Create example with missing comparison field
	missingExample := map[string]any{
		"temperature": 105,
		// threshold is missing
		"sensor_id": "sensor-001",
		"timestamp": "2025-01-15T10:30:00Z",
	}

	missingBytes, _ := json.MarshalIndent(missingExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "not_match_2_missing_field.json"), missingBytes)

	// Create example with type mismatch
	typeMismatchExample := map[string]any{
		"temperature": "105", // String instead of number
		"threshold":   100,
		"sensor_id":   "sensor-001",
		"timestamp":   "2025-01-15T10:30:00Z",
	}

	typeMismatchBytes, _ := json.MarshalIndent(typeMismatchExample, "", "  ")
	writeOrWarn(filepath.Join(testDir, "match_2_type_coercion.json"), typeMismatchBytes)

	// Generate comprehensive README
	readme := `# Test Suite for Rule with Variable Comparisons

This rule uses variable-to-variable comparisons in conditions.

## Template Syntax

This rule uses {braces} templates on both sides of a comparison:

` + "```yaml" + `
conditions:
  items:
    - field: "{temperature}"    # Left side: message field
      operator: gt
      value: "{threshold}"      # Right side: another message field (or @kv, @time, etc.)
` + "```" + `

## Test Files

### match_1_above_threshold.json
- Both fields present (temperature and threshold)
- Comparison passes (temperature > threshold)
- Expected to match and generate action

### not_match_1_below_threshold.json
- Both fields present
- Comparison fails (temperature < threshold)
- Expected to NOT match

### not_match_2_missing_field.json
- Missing the comparison field (threshold)
- Expected to NOT match (missing variables fail gracefully)

### match_2_type_coercion.json
- Tests automatic type coercion
- temperature is string "105", threshold is number 100
- Should match due to automatic coercion

## Tips for Variable Comparison Rules

### 1. Always Test Both Fields Present
This is your happy path - both variables exist and comparison works.

### 2. Test Missing Fields
Ensure your rule handles missing variables gracefully (should fail the condition).

### 3. Test Type Mismatches
The engine performs automatic type coercion:
- String "100" == Number 100 → true
- String "100" > Number 50 → true (coerced to number)
- But be aware of edge cases!

### 4. Use KV for Dynamic Thresholds
` + "```yaml" + `
field: "{temperature}"
operator: gt
value: "{@kv.sensor_config.{sensor_id}:max_temp}"
` + "```" + `

**Important**: Update **mock_kv_data.json** if using KV lookups!

### 5. Add Output Validation
Create a **match_1_output.json** file to validate the generated action:
` + "```json" + `
{
  "subject": "alerts.sensor-001.high",
  "payload": {
    "sensor_id": "sensor-001",
    "temperature": 105,
    "threshold": 100
  }
}
` + "```" + `

## Common Patterns

### Dynamic Threshold (from message)
` + "```yaml" + `
field: "{temperature}"
operator: gt
value: "{threshold}"
` + "```" + `

### Dynamic Threshold (from KV)
` + "```yaml" + `
field: "{temperature}"
operator: gt
value: "{@kv.config.{sensor_id}:max_temp}"
` + "```" + `

### Cross-Field Validation
` + "```yaml" + `
field: "{end_time}"
operator: gt
value: "{start_time}"
` + "```" + `

### Time-Based Comparison
` + "```yaml" + `
field: "{scheduled_hour}"
operator: eq
value: "{@time.hour}"
` + "```" + `

### Range Validation (Multiple Comparisons)
` + "```yaml" + `
conditions:
  operator: and
  items:
    - field: "{value}"
      operator: gte
      value: "{min_threshold}"
    - field: "{value}"
      operator: lte
      value: "{max_threshold}"
` + "```" + `

## Type Coercion Rules

The engine automatically handles type conversions:

| Left Type | Right Type | Comparison Behavior |
|-----------|------------|---------------------|
| number    | number     | Numeric comparison |
| string    | string     | String comparison (case-sensitive) |
| number    | string     | String coerced to number |
| string    | number     | String coerced to number |
| boolean   | boolean    | Boolean comparison |
| boolean   | string     | String coerced to boolean ("true"/"false") |

**Pro Tip**: Keep types consistent in your data for predictable behavior!

## Troubleshooting

### Variable Not Found Error
` + "```" + `
Error: variable not found: threshold
` + "```" + `
**Solution**: Ensure the field exists in your test JSON file.

### Type Mismatch Unexpected Results
` + "```json" + `
{"temperature": "not_a_number", "threshold": 100}
` + "```" + `
**Solution**: Type coercion may fail silently. Validate your data types!

### KV Lookup Returns Empty
` + "```yaml" + `
value: "{@kv.config.{sensor_id}:max_temp}"
` + "```" + `
**Solution**: Check **mock_kv_data.json** has the bucket and key defined.
`

	writeOrWarn(filepath.Join(testDir, "README.md"), []byte(readme))
}

// generateMockKVData creates a mock KV data file for testing
func (t *Tester) generateMockKVData(testDir string, buckets []string) {
	mockKV := make(map[string]map[string]any)

	for _, bucket := range buckets {
		mockKV[bucket] = map[string]any{
			"example-key": map[string]any{
				"field1": "value1",
				"field2": 100,
				"nested": map[string]any{
					"field3": "value3",
				},
			},
		}
	}

	kvBytes, _ := json.MarshalIndent(mockKV, "", "  ")

	writeOrWarn(filepath.Join(testDir, "mock_kv_data.json"), kvBytes)
}

// printScaffoldTips prints helpful tips based on detected features
func (t *Tester) printScaffoldTips(features RuleFeatures) {
	fmt.Println("\n💡 Tips for Your Rule:")

	if features.UsesForEach {
		fmt.Println("   • This rule uses forEach - example files include array handling")
		fmt.Println("   • Update match_1_output.json with expected actions (one per array element)")
		fmt.Println("   • Test with empty arrays and filtered elements")
	}

	if features.HasVariableComparisons {
		fmt.Println("   • This rule uses variable comparisons - test with missing fields")
		fmt.Println("   • Consider type coercion edge cases (string vs number)")
		fmt.Println("   • Test both passing and failing comparisons")
	}

	if features.HasKVLookups {
		fmt.Println("   • This rule uses KV lookups - update mock_kv_data.json")
		fmt.Printf("   • KV buckets detected: %s\n", strings.Join(features.KVBuckets, ", "))
		fmt.Println("   • Ensure mock data matches your @kv.bucket.key:path references")
	}

	if features.HasTimeConditions {
		fmt.Println("   • This rule uses time conditions - update mockTime in _test_config.json")
		fmt.Println("   • Test with different hours/days to verify time logic")
	}

	if features.HasArrayOperators {
		fmt.Println("   • This rule uses array operators (any/all/none)")
		fmt.Println("   • Test with arrays of different sizes and match patterns")
	}

	if features.HasExistenceChecks {
		fmt.Printf("   • This rule checks whether fields are present: %s\n", strings.Join(features.ExistenceFields, ", "))
		fmt.Println("   • Add a test with each field removed — a null value counts as missing too")
	}

	if features.IsHTTPTrigger {
		fmt.Println("   • HTTP trigger: set \"headers\" in _test_config.json to resolve {@header.Name}")
		fmt.Println("     — and to pick the body decoder, e.g. \"Content-Type\": \"application/x-www-form-urlencoded\"")
		fmt.Println("   • Set \"query\" (name → value) to resolve {@query.name}")
		fmt.Println("   • A message file may hold a form body or plain text, not just JSON")
	}

	fmt.Println("\n📖 Template Syntax Reminders:")
	fmt.Println("   • All condition fields use {braces}: {temperature}")
	fmt.Println("   • System variables use {braces}: {@time.hour}, {@kv.bucket.key:field}")
	fmt.Println("   • Compare against another variable: value: \"{threshold}\"")
	fmt.Println("   • ForEach fields use {braces}: forEach: \"{items}\"")
}

// CheckOptions describes the one event `rule-cli check` evaluates a rule against.
type CheckOptions struct {
	RulePath    string
	RuleIndex   int    // which rule in a multi-rule file; -1 = the only one
	MessagePath string // optional: an HTTP request may have no body, and a schedule never does
	Subject     string // overrides the trigger's subject, for a trigger with wildcards
	Path        string // overrides the trigger's path, likewise
	Method      string // overrides the trigger's method
	Time        string // RFC3339; the real clock when empty
	KVMockPath  string
	Headers     map[string]string
	Query       rule.QueryParams
}

// QuickCheck evaluates one rule against one event and prints what it would do.
func (t *Tester) QuickCheck(opts CheckOptions) error {
	rules, err := loadSingleRuleFile(opts.RulePath)
	if err != nil {
		return fmt.Errorf("could not load or parse rule file %s: %w", opts.RulePath, err)
	}
	if len(rules) == 0 {
		return fmt.Errorf("no rules in %s", opts.RulePath)
	}

	// Resolve which rule to use
	ruleIndex := opts.RuleIndex
	if ruleIndex == -1 {
		if len(rules) > 1 {
			fmt.Printf("File contains %d rules. Use --rule-index (-n) to select one:\n\n", len(rules))
			for i := range rules {
				fmt.Printf("  %d: %s\n", i, describeTrigger(&rules[i]))
			}
			return errors.New("multiple rules found, specify --rule-index")
		}
		ruleIndex = 0
	}
	if ruleIndex < 0 || ruleIndex >= len(rules) {
		return fmt.Errorf("rule index %d out of range (file has %d rules, indices 0-%d)", ruleIndex, len(rules), len(rules)-1)
	}
	r := rules[ruleIndex]

	if len(rules) > 1 {
		fmt.Printf("Using rule %d: %s\n\n", ruleIndex, describeTrigger(&r))
	}

	// Setup test config based on the actual rule trigger. Headers come from
	// --header so a quick check can exercise header-driven behavior, including
	// the Content-Type that selects the payload decoder.
	headers := opts.Headers
	if headers == nil {
		headers = make(map[string]string)
	}
	testConfig := &Config{Headers: headers, Query: opts.Query, MockTime: opts.Time}
	switch {
	case r.Trigger.NATS != nil:
		testConfig.MockTrigger.NATS = r.Trigger.NATS
		if opts.Subject != "" {
			testConfig.MockTrigger.NATS.Subject = opts.Subject
		}
		fmt.Printf("▶ Running Quick Check (NATS) on subject: %s\n\n", testConfig.MockTrigger.NATS.Subject)
	case r.Trigger.HTTP != nil:
		testConfig.MockTrigger.HTTP = r.Trigger.HTTP
		if opts.Path != "" {
			testConfig.MockTrigger.HTTP.Path = opts.Path
		}
		if opts.Method != "" {
			testConfig.MockTrigger.HTTP.Method = strings.ToUpper(opts.Method)
		}
		fmt.Printf("▶ Running Quick Check (HTTP) on path: %s, method: %s\n\n", testConfig.MockTrigger.HTTP.Path, testConfig.MockTrigger.HTTP.Method)
	case r.Trigger.Schedule != nil:
		fmt.Printf("▶ Running Quick Check (Schedule) as if %q had just fired\n\n", r.Trigger.Schedule.Cron)
	default:
		return errors.New("rule has no valid trigger")
	}

	kvData := loadMockKV(opts.KVMockPath)
	processor, err := setupTestProcessor(opts.RulePath, ruleIndex, kvData, testConfig, t.Verbose)
	if err != nil {
		return err
	}

	var msgBytes []byte
	if opts.MessagePath != "" {
		msgBytes, err = os.ReadFile(opts.MessagePath)
		if err != nil {
			return fmt.Errorf("failed to read message file %s: %w", opts.MessagePath, err)
		}
	} else if r.Trigger.NATS != nil {
		return errors.New("a NATS-triggered rule needs a message: pass --message <file>")
	}

	start := time.Now()
	outcome, err := fire(processor, testConfig, msgBytes)
	// The tester reports every evaluated action, so it uses Outcome.All() —
	// trailing-throttled ones are shown tagged rather than actually held.
	actions := outcome.All()
	duration := time.Since(start)

	if err != nil {
		return fmt.Errorf("processing error: %w", err)
	}

	if len(actions) > 0 {
		fmt.Println("Rule Matched: True")
		fmt.Printf("Actions Generated: %d\n", len(actions))
		fmt.Printf("Processing Time: %v\n", duration)
		for i, action := range actions {
			fmt.Printf("\n--- Rendered Action %d ---\n", i+1)
			if action.NATS != nil {
				fmt.Printf("Type: NATS\n")
				fmt.Printf("Subject: %s\n", action.NATS.Subject)
				if action.NATS.Passthrough {
					fmt.Printf("Payload: %s (passthrough)\n", string(action.NATS.RawPayload))
				} else {
					fmt.Printf("Payload: %s\n", action.NATS.Payload)
				}
				if len(action.NATS.Headers) > 0 {
					fmt.Printf("Headers: %v\n", action.NATS.Headers)
				}
			} else if action.HTTP != nil {
				fmt.Printf("Type: HTTP\n")
				fmt.Printf("URL: %s\n", action.HTTP.URL)
				fmt.Printf("Method: %s\n", action.HTTP.Method)
				if action.HTTP.Passthrough {
					fmt.Printf("Payload: %s (passthrough)\n", string(action.HTTP.RawPayload))
				} else {
					fmt.Printf("Payload: %s\n", action.HTTP.Payload)
				}
				if len(action.HTTP.Headers) > 0 {
					fmt.Printf("Headers: %v\n", action.HTTP.Headers)
				}
			} else if action.Respond != nil {
				fmt.Printf("Type: Respond\n")
				status := action.Respond.StatusCode
				if status == 0 {
					status = 200
				}
				fmt.Printf("Status Code: %d\n", status)
				if action.Respond.Passthrough {
					fmt.Printf("Payload: %s (passthrough)\n", string(action.Respond.RawPayload))
				} else {
					fmt.Printf("Payload: %s\n", action.Respond.Payload)
				}
				if len(action.Respond.Headers) > 0 {
					fmt.Printf("Headers: %v\n", action.Respond.Headers)
				}
			}
			// A trailing-mode action throttle does not drop the action, it holds
			// it. Say so, so the output is not mistaken for an immediate publish.
			if action.Defer != nil {
				fmt.Printf("Deferred: held %v under throttle key %q; the last batch in the window is what fires\n",
					action.Defer.Window, action.Defer.Key)
			}
			fmt.Println("-----------------------")
		}
	} else if len(outcome.Errors) == 0 {
		fmt.Println("Rule Matched: False")
		fmt.Printf("Processing Time: %v\n", duration)
	}
	if len(outcome.Errors) > 0 {
		return fmt.Errorf("the rule matched, but its action failed: %w", errors.Join(outcome.Errors...))
	}
	return nil
}

// fire sends one mock event through the processor. With no NATS or HTTP trigger
// in the config, the rules under test are schedule rules: each is fired once, as
// its cron would, with the time taken from mockTime and no message.
func fire(processor *rule.Processor, cfg *Config, msg []byte) (rule.Outcome, error) {
	switch {
	case cfg.MockTrigger.NATS != nil:
		return processor.ProcessNATS(cfg.MockTrigger.NATS.Subject, msg, cfg.Headers)
	case cfg.MockTrigger.HTTP != nil:
		return processor.ProcessHTTP(cfg.MockTrigger.HTTP.Path, cfg.MockTrigger.HTTP.Method, msg, cfg.Headers, cfg.Query)
	}

	schedules := processor.ScheduleRules()
	if len(schedules) == 0 {
		return rule.Outcome{}, errors.New("no mock trigger specified in test config")
	}
	var all rule.Outcome
	for _, r := range schedules {
		one, err := processor.ProcessSchedule(r)
		if err != nil {
			return all, err
		}
		all.Immediate = append(all.Immediate, one.Immediate...)
		all.Deferred = append(all.Deferred, one.Deferred...)
		all.Errors = append(all.Errors, one.Errors...)
	}
	return all, nil
}

// RunBatchTest executes all test suites found in a directory.
func (t *Tester) RunBatchTest(rulesDir string) (Summary, error) {
	startTime := time.Now()
	testGroups, err := t.collectTestGroups(rulesDir)
	if err != nil {
		return Summary{}, fmt.Errorf("failed to collect test groups: %w", err)
	}
	var summary Summary
	if t.ParallelWorkers > 0 {
		summary = t.runTestsParallel(testGroups)
	} else {
		summary = t.runTestsSequential(testGroups)
	}
	summary.DurationMs = time.Since(startTime).Milliseconds()
	return summary, nil
}

func (t *Tester) runTestsSequential(groups []Group) Summary {
	summary := Summary{}
	for _, group := range groups {
		if !t.Quiet {
			if group.Index >= 0 {
				fmt.Printf("=== RULE: %s [rule %d] ===\n", group.RulePath, group.Index)
			} else {
				fmt.Printf("=== RULE: %s ===\n", group.RulePath)
			}
		}
		processor, err := setupTestProcessor(group.RulePath, group.Index, group.KVData, group.Config, false)
		if err != nil {
			// A rule that fails to load must surface as failures, not silent "no match".
			if !t.Quiet {
				fmt.Printf("  ✖ failed to load rule: %v\n\n", err)
			}
			for _, testFile := range group.TestFiles {
				summary.Total++
				summary.Failed++
				summary.Results = append(summary.Results, Result{
					File:   testDisplayName(testFile),
					Passed: false,
					Error:  err.Error(),
				})
			}
			continue
		}
		for _, testFile := range group.TestFiles {
			baseName := filepath.Base(testFile)
			summary.Total++
			result := t.runSingleTestCase(processor, testFile, group.Config)
			summary.Results = append(summary.Results, result)
			if result.Passed {
				summary.Passed++
			} else {
				summary.Failed++
			}
			if !t.Quiet {
				if result.Passed {
					fmt.Printf("  ✓ %s (%dms)\n", baseName, result.DurationMs)
				} else {
					fmt.Printf("  ✖ %s (%dms)\n", baseName, result.DurationMs)
					if t.Verbose && result.Error != "" {
						fmt.Printf("    Error: %s\n", result.Error)
						if result.Details != "" {
							fmt.Printf("    Details: %s\n", result.Details)
						}
					}
				}
			}
		}
		if !t.Quiet {
			fmt.Println()
		}
	}
	return summary
}

func (t *Tester) runTestsParallel(groups []Group) Summary {
	jobs := make(chan Job, 100)
	results := make(chan Result, 100)
	var wg sync.WaitGroup
	for i := 0; i < t.ParallelWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				results <- t.runSingleTestCase(j.Processor, j.TestFile, j.Config)
			}
		}()
	}
	go func() {
		for _, group := range groups {
			processor, err := setupTestProcessor(group.RulePath, group.Index, group.KVData, group.Config, false)
			if err != nil {
				// A rule that fails to load surfaces as a failed result per test file.
				for _, testFile := range group.TestFiles {
					results <- Result{
						File:   testDisplayName(testFile),
						Passed: false,
						Error:  err.Error(),
					}
				}
				continue
			}
			for _, testFile := range group.TestFiles {
				jobs <- Job{
					Processor: processor,
					TestFile:  testFile,
					Config:    group.Config,
					Verbose:   t.Verbose,
				}
			}
		}
		close(jobs)
	}()
	go func() {
		wg.Wait()
		close(results)
	}()
	summary := Summary{}
	for result := range results {
		summary.Total++
		summary.Results = append(summary.Results, result)
		if result.Passed {
			summary.Passed++
		} else {
			summary.Failed++
		}
		if !t.Quiet {
			// No per-rule grouping here: results arrive in completion order.
			if result.Passed {
				fmt.Printf("  ✓ %s (%dms)\n", result.File, result.DurationMs)
			} else {
				fmt.Printf("  ✖ %s (%dms)\n", result.File, result.DurationMs)
			}
		}
	}
	return summary
}

// runSingleTestCase updated to handle multiple actions (forEach support)
func (t *Tester) runSingleTestCase(processor *rule.Processor, messagePath string, testConfig *Config) Result {
	start := time.Now()
	baseName := filepath.Base(messagePath)
	shouldMatch := strings.HasPrefix(baseName, "match_")
	result := Result{File: testDisplayName(messagePath)}

	msgBytes, err := os.ReadFile(messagePath)
	if err != nil {
		result.Error = fmt.Sprintf("could not read message file: %v", err)
		result.DurationMs = time.Since(start).Milliseconds()
		return result
	}

	outcome, err := fire(processor, testConfig, msgBytes)
	// Expected-output assertions cover every evaluated action, so this uses
	// Outcome.All(): a trailing-throttled action still counts as produced.
	actions := outcome.All()
	result.DurationMs = time.Since(start).Milliseconds()

	if err != nil {
		result.Error = fmt.Sprintf("processing error: %v", err)
		return result
	}

	matched := len(actions) > 0
	if shouldMatch && !matched && len(outcome.Errors) > 0 {
		result.Error = fmt.Sprintf("the rule matched, but its action failed: %v", errors.Join(outcome.Errors...))
		return result
	}
	if matched != shouldMatch {
		result.Error = fmt.Sprintf("expected match=%v, got match=%v", shouldMatch, matched)
		return result
	}

	// If a match was expected, and an output file exists, validate ALL actions
	if matched {
		outputFile := strings.TrimSuffix(messagePath, ".json") + "_output.json"
		if _, err := os.Stat(outputFile); !os.IsNotExist(err) {
			// Pass all actions for validation (supports both single and multiple)
			if err := validateOutputMultiple(actions, outputFile); err != nil {
				result.Error = fmt.Sprintf("output validation failed: %v", err)
				if t.Verbose {
					result.Details = fmt.Sprintf("Expected output file: %s\nActions generated: %d", outputFile, len(actions))
				}
				return result
			}
		}
	}

	result.Passed = true
	return result
}

// validateOutputMultiple handles both single action and multiple actions (forEach)
func validateOutputMultiple(actions []*rule.Action, outputFile string) error {
	expectedBytes, err := os.ReadFile(outputFile)
	if err != nil {
		return fmt.Errorf("failed to read output file: %w", err)
	}

	// TRY 1: Parse as array of ExpectedOutput (forEach case)
	var expectedArray []ExpectedOutput
	if err := json.Unmarshal(expectedBytes, &expectedArray); err == nil {
		// Successfully parsed as array - validate each action
		if len(actions) != len(expectedArray) {
			return fmt.Errorf("action count mismatch: got %d actions, expected %d", len(actions), len(expectedArray))
		}

		for i, action := range actions {
			if err := validateSingleOutput(action, &expectedArray[i]); err != nil {
				return fmt.Errorf("action %d validation failed: %w", i+1, err)
			}
		}
		return nil
	}

	// TRY 2: Parse as single ExpectedOutput (backward compatibility)
	var expectedSingle ExpectedOutput
	if err := json.Unmarshal(expectedBytes, &expectedSingle); err != nil {
		return fmt.Errorf("output file is neither valid array nor valid single object: %w", err)
	}

	// Single expected output - should have exactly 1 action
	if len(actions) != 1 {
		return fmt.Errorf("expected 1 action (single output format), got %d actions", len(actions))
	}

	return validateSingleOutput(actions[0], &expectedSingle)
}

// validateSingleOutput validates one action against one expected output
func validateSingleOutput(action *rule.Action, expected *ExpectedOutput) error {
	if action.NATS != nil {
		return validateNATSOutput(action.NATS, expected)
	} else if action.HTTP != nil {
		return validateHTTPOutput(action.HTTP, expected)
	} else if action.Respond != nil {
		return validateRespondOutput(action.Respond, expected)
	}
	return errors.New("action has no NATS, HTTP, or respond configuration")
}

func validateNATSOutput(action *rule.NATSAction, expected *ExpectedOutput) error {
	if expected.Subject != "" && action.Subject != expected.Subject {
		return fmt.Errorf("subject mismatch: got %q, want %q", action.Subject, expected.Subject)
	}
	if expected.Payload != nil {
		if err := validatePayload(action.Payload, action.Passthrough, action.RawPayload, expected.Payload); err != nil {
			return err
		}
	}
	if len(expected.Headers) > 0 {
		if err := validateHeaders(action.Headers, expected.Headers); err != nil {
			return fmt.Errorf("headers mismatch: %w", err)
		}
	}
	return nil
}

func validateHTTPOutput(action *rule.HTTPAction, expected *ExpectedOutput) error {
	if expected.URL != "" && action.URL != expected.URL {
		return fmt.Errorf("URL mismatch: got %q, want %q", action.URL, expected.URL)
	}
	if expected.Method != "" && action.Method != expected.Method {
		return fmt.Errorf("method mismatch: got %q, want %q", action.Method, expected.Method)
	}
	if expected.Payload != nil {
		if err := validatePayload(action.Payload, action.Passthrough, action.RawPayload, expected.Payload); err != nil {
			return err
		}
	}
	if len(expected.Headers) > 0 {
		if err := validateHeaders(action.Headers, expected.Headers); err != nil {
			return fmt.Errorf("headers mismatch: %w", err)
		}
	}
	return nil
}

func validateRespondOutput(action *rule.RespondAction, expected *ExpectedOutput) error {
	if expected.StatusCode != 0 {
		got := action.StatusCode
		if got == 0 {
			got = 200
		}
		if got != expected.StatusCode {
			return fmt.Errorf("statusCode mismatch: got %d, want %d", got, expected.StatusCode)
		}
	}
	if expected.Payload != nil {
		if err := validatePayload(action.Payload, action.Passthrough, action.RawPayload, expected.Payload); err != nil {
			return err
		}
	}
	if len(expected.Headers) > 0 {
		if err := validateHeaders(action.Headers, expected.Headers); err != nil {
			return fmt.Errorf("headers mismatch: %w", err)
		}
	}
	return nil
}

func validatePayload(payload string, passthrough bool, rawPayload []byte, expectedPayload json.RawMessage) error {
	var actualPayload, expectedParsed any
	payloadBytes := []byte(payload)
	if passthrough {
		payloadBytes = rawPayload
	}
	if err := json.Unmarshal(payloadBytes, &actualPayload); err != nil {
		return fmt.Errorf("could not unmarshal actual payload: %w", err)
	}
	if err := json.Unmarshal(expectedPayload, &expectedParsed); err != nil {
		return fmt.Errorf("could not unmarshal expected payload: %w", err)
	}
	actualCanon, _ := json.Marshal(actualPayload)
	expectedCanon, _ := json.Marshal(expectedParsed)
	if string(actualCanon) != string(expectedCanon) {
		return fmt.Errorf("payload mismatch:\ngot:  %s\nwant: %s", string(actualCanon), string(expectedCanon))
	}
	return nil
}

// validateHeaders checks if actual headers match expected headers
func validateHeaders(actualHeaders, expectedHeaders map[string]string) error {
	for key, expectedValue := range expectedHeaders {
		actualValue, exists := actualHeaders[key]
		if !exists {
			return fmt.Errorf("missing header %q", key)
		}
		if actualValue != expectedValue {
			return fmt.Errorf("header %q: got %q, want %q", key, actualValue, expectedValue)
		}
	}
	return nil
}

// --- Helper Functions ---

func (t *Tester) collectTestGroups(rulesDir string) ([]Group, error) {
	var testGroups []Group
	err := filepath.Walk(rulesDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && strings.HasSuffix(info.Name(), "_test") {
			return filepath.SkipDir
		}
		if info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".yaml" && ext != ".yml" {
			return nil
		}
		testDir := strings.TrimSuffix(path, filepath.Ext(path)) + "_test"
		if _, err := os.Stat(testDir); os.IsNotExist(err) {
			return nil
		}

		// Check for _rule_N/ subdirectories (multi-rule mode)
		ruleSubDirs := findRuleSubDirs(testDir)
		if len(ruleSubDirs) > 0 {
			for _, dirName := range ruleSubDirs {
				idx := parseRuleIndex(dirName)
				subDirPath := filepath.Join(testDir, dirName)
				validTests := collectTestFiles(subDirPath)
				if len(validTests) > 0 {
					testGroups = append(testGroups, Group{
						RulePath:  path,
						TestDir:   subDirPath,
						TestFiles: validTests,
						KVData:    loadMockKV(filepath.Join(subDirPath, "mock_kv_data.json")),
						Config:    loadTestConfig(filepath.Join(subDirPath, "_test_config.json")),
						Index:     idx,
					})
				}
			}
		} else {
			// Flat layout (single-rule / legacy mode)
			validTests := collectTestFiles(testDir)
			if len(validTests) > 0 {
				testGroups = append(testGroups, Group{
					RulePath:  path,
					TestDir:   testDir,
					TestFiles: validTests,
					KVData:    loadMockKV(filepath.Join(testDir, "mock_kv_data.json")),
					Config:    loadTestConfig(filepath.Join(testDir, "_test_config.json")),
					Index:     -1,
				})
			}
		}
		return nil
	})
	return testGroups, err
}

// setupTestProcessor builds a processor from rulePath. ruleIndex >= 0 loads only
// that rule, so a check or a _rule_N/ test group sees the selected rule alone —
// with the whole file loaded, any sibling rule on the same subject would also
// fire and its actions would be reported as the selected rule's. -1 loads every
// rule (single-rule files and flat test layouts).
func setupTestProcessor(rulePath string, ruleIndex int, kvData map[string]map[string]any, testConfig *Config, verbose bool) (*rule.Processor, error) {
	log := logger.NewNop()
	var bucketNames []string
	for bucket := range kvData {
		bucketNames = append(bucketNames, bucket)
	}
	loader := rule.NewLoader(log, bucketNames)
	// Only load the specific rule file for this test group
	rules, err := loader.LoadFromFile(rulePath)
	if err != nil {
		return nil, fmt.Errorf("failed to load rules from %s: %w", rulePath, err)
	}
	if ruleIndex >= 0 {
		if ruleIndex >= len(rules) {
			return nil, fmt.Errorf("rule index %d out of range (%s has %d rules)", ruleIndex, rulePath, len(rules))
		}
		rules = rules[ruleIndex : ruleIndex+1]
	}

	var procOpts []rule.Option

	if kvData != nil {
		cache := rule.NewLocalKVCache(log)
		for bucket, keys := range kvData {
			for key, val := range keys {
				cache.Set(bucket, key, val)
			}
		}
		procOpts = append(procOpts, rule.WithKVContext(rule.NewKVContext(nil, log, cache)))
	}

	if testConfig.MockSignature != nil {
		procOpts = append(procOpts, rule.WithSignatureVerification(
			rule.NewSignatureVerification(true, "Nats-Public-Key", "Nats-Signature")))
	}

	// Mock time is an option rather than a later setter, so a malformed value is
	// reported instead of quietly evaluating the rule against the real clock.
	if testConfig.MockTime != "" {
		t, err := time.Parse(time.RFC3339, testConfig.MockTime)
		if err != nil {
			return nil, fmt.Errorf("invalid mockTime %q in %s (want RFC3339): %w", testConfig.MockTime, rulePath, err)
		}
		procOpts = append(procOpts, rule.WithTimeProvider(rule.NewMockTimeProvider(t)))
	}

	processor := rule.NewProcessor(log, procOpts...)
	if err := processor.LoadRules(rules); err != nil {
		return nil, fmt.Errorf("failed to load rules into processor from %s: %w", rulePath, err)
	}

	return processor, nil
}

// writeOrWarn writes a scaffold file, warning on stderr instead of failing —
// a partial scaffold is still useful, but a silent one isn't.
func writeOrWarn(path string, data []byte) {
	if err := os.WriteFile(path, data, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "⚠️  failed to write %s: %v\n", path, err)
	}
}

func loadTestConfig(path string) *Config {
	config := &Config{Headers: make(map[string]string)}
	bytes, err := os.ReadFile(path)
	if err != nil {
		return config
	}
	if err := json.Unmarshal(bytes, &config); err != nil {
		fmt.Fprintf(os.Stderr, "⚠️  ignoring malformed test config %s: %v\n", path, err)
	}
	if config.Headers == nil {
		config.Headers = make(map[string]string)
	} else {
		// Canonicalize header keys so test inputs match what the rule engine sees in production.
		canonical := make(map[string]string, len(config.Headers))
		for k, v := range config.Headers {
			canonical[textproto.CanonicalMIMEHeaderKey(k)] = v
		}
		config.Headers = canonical
	}
	return config
}

func loadSingleRuleFile(path string) ([]rule.Rule, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rules []rule.Rule
	if err := yaml.Unmarshal(data, &rules); err != nil {
		return nil, err
	}
	return rules, nil
}

func loadMockKV(path string) map[string]map[string]any {
	bytes, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var data map[string]map[string]any
	if err := json.Unmarshal(bytes, &data); err != nil {
		fmt.Fprintf(os.Stderr, "⚠️  ignoring malformed mock KV data %s: %v\n", path, err)
	}
	return data
}

// findRuleSubDirs returns sorted _rule_N directory names within a test directory.
func findRuleSubDirs(testDir string) []string {
	entries, err := os.ReadDir(testDir)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "_rule_") {
			if parseRuleIndex(e.Name()) >= 0 {
				dirs = append(dirs, e.Name())
			}
		}
	}
	sort.Strings(dirs)
	return dirs
}

// parseRuleIndex extracts N from a "_rule_N" directory name. Returns -1 on bad format.
func parseRuleIndex(name string) int {
	prefix := "_rule_"
	if !strings.HasPrefix(name, prefix) {
		return -1
	}
	n, err := strconv.Atoi(name[len(prefix):])
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// describeTrigger returns a short human-readable description of a rule's trigger.
func describeTrigger(r *rule.Rule) string {
	if r.Name != "" {
		return fmt.Sprintf("%q (%s)", r.Name, triggerSummary(r))
	}
	return triggerSummary(r)
}

func triggerSummary(r *rule.Rule) string {
	if r.Trigger.NATS != nil {
		return fmt.Sprintf("NATS %s", r.Trigger.NATS.Subject)
	}
	if r.Trigger.HTTP != nil {
		method := r.Trigger.HTTP.Method
		if method == "" {
			method = "*"
		}
		return fmt.Sprintf("HTTP %s %s", method, r.Trigger.HTTP.Path)
	}
	if r.Trigger.Schedule != nil {
		return fmt.Sprintf("Schedule %s", r.Trigger.Schedule.Cron)
	}
	return "unknown"
}

// collectTestFiles returns valid test JSON files from a directory,
// excluding _output.json, mock_kv_data.json, and _test_config.json.
func collectTestFiles(dir string) []string {
	testFiles, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var valid []string
	for _, f := range testFiles {
		baseName := filepath.Base(f)
		if !strings.HasSuffix(baseName, "_output.json") && baseName != "mock_kv_data.json" && baseName != "_test_config.json" {
			valid = append(valid, f)
		}
	}
	return valid
}

// testDisplayName names a test file in results. Files in a _rule_N/ group keep
// that prefix: a multi-rule suite repeats names like match_1.json in every
// group, and parallel runs interleave groups, so the bare name can't say which
// rule failed.
func testDisplayName(testFile string) string {
	base := filepath.Base(testFile)
	if dir := filepath.Base(filepath.Dir(testFile)); parseRuleIndex(dir) >= 0 {
		return dir + "/" + base
	}
	return base
}
