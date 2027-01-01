# Rule CLI (`rule-cli`)

The `rule-cli` is a powerful command-line utility for creating, testing, and validating your rules in a fast, offline environment. It is the primary tool for managing the lifecycle of rules for all rule-router features (router, gateway, and scheduler).

This tool streamlines the developer workflow by providing both rapid, template-based scaffolding for common patterns and a flexible, interactive builder for custom rules. It is essential for maintaining a high-quality, reliable ruleset and integrating rule validation into a modern CI/CD workflow.

-----

## Features

*   **Interactive Rule Builder**: A step-by-step wizard that guides you through creating complex rules, including nested conditions, `forEach` actions, and cron schedule triggers. Supports building multiple rules into a single file.
*   **Template-Based Scaffolding**: Quickly generate rules for common use cases like NATS-to-NATS routing, batch processing, KV enrichment, HTTP webhooks, and cron schedules.
*   **Unified Testing**: Test NATS, HTTP, and schedule rules with a single tool.
*   **Multi-Rule File Support**: Scaffold, test, and check rules in files containing multiple rules with per-rule test directories.
*   **Full `forEach` Support**: Intelligently scaffolds, tests, and validates rules that use `forEach` for batch processing, including multi-action output validation.
*   **Primitive Message Support**: Test rules with strings, numbers, and arrays at the root.
*   **Linting**: Quickly validate the YAML syntax and structure of all rule files, with the checks the router makes, including misspelled keys.
*   **Batch Testing**: Run a full suite of tests for your entire ruleset.
*   **Dependency Mocking**: Isolate your tests by providing mock data for NATS KV stores, mock timestamps for time-based rules, and mock signature verification results.
*   **CI/CD Friendly**: Multiple output formats (human-readable or JSON) for easy integration.
*   **KV Push and Pull**: Push validated rule files to a NATS KV bucket for hot-reload deployments and GitOps workflows, and save a bucket's rules back to files.
*   **Portable & Self-Contained**: A single, dependency-free binary that works on any platform.

-----

## Quick Start

### 1. Create a New Rule

You can create a rule either interactively or from a template.

**Option A: Interactive Builder (Recommended for custom rules)**

Run the `new` command without any flags to start the interactive wizard. It will guide you through creating a trigger, conditions, and an action.

```bash
./rule-cli new
```

**Option B: From a Template (Fastest for common patterns)**

First, list the available templates:

```bash
./rule-cli new --list
```
```
Available templates:
  - http-bridge
  - http-forEach
  - http-form-webhook
  - http-inbound-hmac
  - http-inbound
  - http-outbound
  - http-respond
  - nats-array-operators
  - nats-basic
  - nats-core-mode
  - nats-forEach
  - nats-kv-enrichment
  - nats-reply
  - nats-throttle-trailing
  - nats-throttle
  - schedule-basic
  - schedule-poll
  - signature-verification
```

Then, create a rule from a template. The CLI will automatically place it in the `rules/` directory if it exists.

```bash
# Create a basic NATS rule
./rule-cli new --template=nats-basic --output=rules/my-first-rule.yaml

# Create a rule for batch processing
./rule-cli new --template=nats-forEach --output=rules/my-batch-rule.yaml

# Create a cron schedule rule
./rule-cli new --template=schedule-basic --output=rules/scheduler/my-schedule.yaml

# Create an HTTP-poll-to-NATS rule (cron-driven GET that republishes the response)
./rule-cli new --template=schedule-poll --output=rules/scheduler/my-poll.yaml
```

### 2. Scaffold Tests

After creating a rule, use the `scaffold` command to generate a test directory. The tool will smartly inspect your rule and **automatically detect `forEach` operations** to generate appropriate array-based test examples.

```bash
./rule-cli scaffold rules/my-batch-rule.yaml
```

This creates a `rules/my-batch-rule_test/` directory with pre-populated JSON files for you to edit.

**Multi-rule files**: If the YAML file contains multiple rules, scaffold creates per-rule subdirectories (`_rule_0/`, `_rule_1/`, etc.), each with its own `_test_config.json` and example files.

### 3. Write Test Cases

Edit the generated `*.json` files with your sample message data. The filename itself declares the expected outcome.

*   `match_*.json`: The tester will assert that the rule **must** match and generate actions.
*   `not_match_*.json`: The tester will assert that the rule **must not** match.
*   For a schedule rule there is no message, so the content of the file is not read. Set `mockTime` in `_test_config.json` to the moment to test, and leave `mockTrigger` empty.
*   `match_*_output.json`: (Optional) Provide this file to validate the exact content of the generated action(s). For `forEach` rules, this file should contain a JSON array of expected actions.

### 4. Run Tests

Run the `test` command from the root of your project. It will automatically discover and run all test suites.

```bash
./rule-cli test --rules ./rules
```
```
▶ RUNNING TESTS in ./rules/

=== RULE: rules/my-first-rule.yaml ===
  ✓ match_1.json (5ms)
  ✓ not_match_1.json (3ms)

=== RULE: rules/my-batch-rule.yaml ===
  ✓ match_1.json (12ms)
  ✓ not_match_1.json (4ms)
  ✓ not_match_2_empty_array.json (2ms)

=== RULE: rules/webhooks.yaml [rule 0] ===
  ✓ match_1.json (3ms)

=== RULE: rules/webhooks.yaml [rule 1] ===
  ✓ match_1.json (2ms)
  ✓ not_match_1.json (1ms)

--- SUMMARY ---
Total Tests: 8, Passed: 8, Failed: 0
Duration: 30ms
```

The grouped output above is what `--parallel=0` prints. The default parallel run (`--parallel=4`) prints the same results as a flat list in completion order, without the `=== RULE ===` headers, naming multi-rule results `_rule_N/match_1.json`.

For multi-rule files, the test runner detects `_rule_N/` subdirectories within the `_test` directory and runs each independently.

-----

## Full CLI Reference

```
A CLI for creating, testing, and managing rules for rule-router.

Usage:
  rule-cli [command]

Available Commands:
  check       Run a quick check of a single rule against a single message
  completion  Generate the autocompletion script for the specified shell
  help        Help about any command
  kv          Manage rules stored in NATS KV
  lint        Validate the syntax and structure of all rule files in a directory
  new         Create a new rule from a template or interactively
  scaffold    Generate a test directory for a given rule file
  test        Run all test suites for rules in a directory

Flags:
  -h, --help      help for rule-cli
  -v, --version   version for rule-cli
```

### `new` Command

Create new rule files. The interactive wizard covers every trigger, action, and option, and can build multiple rules into a single file. It takes the payload on one line; edit the file for anything longer.

```bash
# Start the interactive builder
rule-cli new

# List available templates
rule-cli new --list

# Show the content of a template
rule-cli new --show=schedule-basic

# Create from a template
rule-cli new --template=http-inbound --output=rules/http/stripe-webhooks.yaml

# Create a schedule rule from template
rule-cli new --template=schedule-basic --output=rules/scheduler/daily-check.yaml

# Create and automatically scaffold tests
rule-cli new --template=nats-forEach --with-tests
```

### `test` Command

Run a batch of test suites.

```bash
# Run all tests in the 'rules' directory
rule-cli test --rules ./rules

# Run with verbose output on failures
rule-cli test --rules ./rules -v

# Run tests sequentially (disable parallelism)
rule-cli test --rules ./rules --parallel=0

# Output results as JSON for CI/CD integration
rule-cli test --rules ./rules --output=json
```

### `lint` Command

Validate all rule files with the checks the router makes when it loads them. Besides invalid rules, they refuse mistakes that would leave a rule behaving differently from how it reads:

- a misspelled or unknown key, such as `condtions:`, which would leave the rule with no conditions
- `recent` without a unit (`300` instead of `"5m"`), and `in` or `not_in` with a single value instead of a list; `recent` and `in` could then never match, and `not_in` always would

```bash
# Lint all rules in the 'rules' directory
rule-cli lint --rules ./rules
```

### `scaffold` Command

Generate a test directory for an existing rule file.

```bash
# Scaffold tests for a single-rule file (auto-detects forEach)
rule-cli scaffold rules/my-rule.yaml

# Scaffold tests for a multi-rule file (creates _rule_N/ subdirectories)
rule-cli scaffold rules/webhooks.yaml
```

### `check` Command

Perform a quick check of a single rule against a single message. A schedule rule has no message: leave out `--message` and it is fired once. `check` does not verify an `hmac` block or `{@signature.*}`.

```bash
# Quick check a rule with a message file
rule-cli check --rule rules/my-rule.yaml --message test-data/message.json

# Override the NATS subject for the test
rule-cli check --rule rules/my-rule.yaml --message msg.json --subject "new.test.subject"

# Give a wildcard HTTP trigger a real path, and choose the method
rule-cli check --rule rules/webhook.yaml --message msg.json --path /webhooks/acme --method POST

# Fire a schedule rule, or test a time condition, at a chosen moment
rule-cli check --rule rules/nightly.yaml --time 2026-01-05T02:00:00Z

# Provide mock KV data for the check
rule-cli check --rule rules/kv-rule.yaml --message msg.json --kv-mock test-data/kv.json

# Check a specific rule in a multi-rule file (0-based index)
rule-cli check --rule rules/webhooks.yaml --message msg.json --rule-index 2

# Set request headers to resolve {@header.Name} in conditions (repeatable)
rule-cli check --rule webhook.yaml --message msg.json \
  --header 'X-GitHub-Event: pull_request'

# Set query parameters to resolve {@query.name} — paste straight from a URL
rule-cli check --rule webhook.yaml --message msg.json --query '?tenant=acme&page=2'
```

For multi-rule files, omitting `--rule-index` lists all rules with their triggers and exits, so you can pick one. The selected rule is checked **alone** — its siblings are not loaded — so when several rules share a trigger subject, the result is that rule's match and actions, not whichever sibling also fired.

#### Testing non-JSON bodies

The `--message` file is sent **verbatim** as the request body, so it can hold a URL-encoded form or plain text as well as JSON. `Content-Type` selects the decoder:

```bash
printf 'device_id=9876&user_id=42&user_name=Neal+Caffrey' > body.form

rule-cli check --rule idface.yaml --message body.form \
  --header 'Content-Type: application/x-www-form-urlencoded'
```

Without that header the same bytes are treated as one raw string (reachable as `{@value}`) rather than as fields, which is the usual reason a form-triggered rule appears not to match. See [Request body formats](../../docs/02-gateway.md#request-body-formats).

### `kv push` Command

Push validated rule files to a NATS KV bucket for use with the [KV Rule Store](../../docs/08-kv-rule-store.md) feature.

```bash
# Push all YAML files in a directory
rule-cli kv push sensors/ --url nats://localhost:4222

# Push a single file
rule-cli kv push sensors/tank.yaml --url nats://localhost:4222

# Push with credentials
rule-cli kv push rules/ --url nats://my-server:4222 --creds /path/to/user.creds

# Preview what would be pushed (validates rules without writing)
rule-cli kv push sensors/ --dry-run

# Push to a custom bucket name
rule-cli kv push rules/ --bucket my-rules
```

The KV key is the file name without its extension, relative to the pushed directory (or the file's own directory): `rule-cli kv push sensors/` stores `sensors/tank.yaml` as `tank`, not `sensors.tank`. Keep file names unique across the directories you push to one bucket, or a later push overwrites an earlier one. `--dry-run` shows the `file -> key` mapping. Directory pushes are **non-recursive** — push each subdirectory separately for nested structures.

All rules are validated before pushing, with the same checks as `lint`. If any rule fails validation, the push is aborted. A missing bucket is created.

### `kv pull` Command

Save the rules in a KV bucket as files, exactly as stored, so that pushing the directory back restores the same keys.

```bash
rule-cli kv pull rules/ --url nats://localhost:4222
```

It takes the same `--url`, `--creds`, and `--bucket` flags as `kv push`. If any file already exists nothing is written; `--force` overwrites.

**» See the [KV Rule Store guide](../../docs/08-kv-rule-store.md) for full details on configuration, GitOps workflows, and how hot-reload works.**

-----

## Testing `forEach` and Array Rules

The `rule-cli` has first-class support for testing array operations.

*   **Scaffolding**: When you run `rule-cli scaffold` on a rule with a `forEach` action, it automatically generates:
    *   An input `match_1.json` file containing an array.
    *   An output `match_1_output.json` file containing a **JSON array** of expected actions.
    *   Edge case tests like `not_match_2_empty_array.json`.

*   **Validation**: The `test` command automatically detects whether the `_output.json` file is a single object (for standard rules) or an array (for `forEach` rules) and validates accordingly. It checks:
    *   The exact number of actions generated.
    *   The content of each action (subject, payload, headers, etc.).
    *   Correct resolution of `{@msg...}` variables from the root message.

**Example `match_1_output.json` for a `forEach` rule:**
```json
[
  {
    "subject": "alerts.critical.A1",
    "payload": {
      "alertId": "A1",
      "message": "High temp",
      "deviceId": "device-123"
    }
  },
  {
    "subject": "alerts.critical.A3",
    "payload": {
      "alertId": "A3",
      "message": "Motion detected",
      "deviceId": "device-123"
    }
  }
]
```

-----

## Testing Multi-Rule Files

When a YAML file contains multiple rules, the test system uses per-rule subdirectories:

```
rules/
  webhooks.yaml                   # contains 3 rules
  webhooks_test/
    _rule_0/                      # tests for rule 0
      _test_config.json
      match_1.json
      match_1_output.json
    _rule_1/                      # tests for rule 1
      _test_config.json
      match_1.json
      not_match_1.json
    _rule_2/                      # tests for rule 2
      _test_config.json
      match_1.json
```

Each `_rule_N/` directory has the same structure as a standard flat test directory — its own `_test_config.json`, `mock_kv_data.json`, match/not_match files, and output files. Each group runs against **only its own rule**, so a `not_match` file for rule 1 fails only if rule 1 matches — a sibling rule on the same subject cannot make it pass or fail. Results are reported as `_rule_N/match_1.json`, since every group has its own `match_1.json`.

**Single-rule files** continue to use the flat layout with no subdirectories (fully backward compatible).

The `scaffold` command automatically detects multi-rule files and creates the appropriate directory structure.

-----

## CI/CD Integration

The `rule-cli` is designed for automation. Use the `lint` and `test` commands in your CI/CD pipeline to guarantee the quality and correctness of your rules before deployment.

**GitHub Actions Example:**
```yaml
name: Rule Tests
on: [push, pull_request]

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      
      - name: Install rule-cli
        run: gh release download --repo skeeeon/rule-router --pattern '*_linux_amd64.tar.gz' --output - | tar -xz rule-cli
        env:
          GH_TOKEN: ${{ github.token }}
      
      - name: Lint Rules
        run: ./rule-cli lint --rules ./rules
      
      - name: Test Rules
        run: ./rule-cli test --rules ./rules --output json > results.json

      - name: Upload Test Results
        uses: actions/upload-artifact@v4
        with:
          name: test-results
          path: results.json

      # Optional: Push rules to NATS KV for hot-reload deployments
      # - name: Push Rules to KV
      #   run: ./rule-cli kv push ./rules --url ${{ secrets.NATS_URL }} --creds ${{ secrets.NATS_CREDS }}
```

-----

## Troubleshooting

*   **"Template not found"**: Ensure the template name you provided to `--template` or `--show` matches one of the names listed by `rule-cli new --list`.
*   **"Tests failed"**: Run `rule-cli test --rules ./rules -v` to get verbose output, which will show the exact mismatch between the generated action and the expected output.
*   **Interactive mode not working**: The interactive builder uses standard input/output. Ensure you are running it in an interactive terminal session.

