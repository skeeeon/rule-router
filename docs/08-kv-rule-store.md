# KV Rule Store

Rules are standalone YAML files, decoupled from the application binaries. When KV rule storage is enabled, the server watches a NATS KV bucket and hot-reloads on any change — you never restart to deploy new routing logic.

This makes rules ideal for a **GitOps workflow**: author rules in version control, validate in CI with `rule-cli lint` and `rule-cli test`, and push to NATS KV on merge.

-----

## Overview

By default, rules are loaded from YAML files in the `rules/` directory at startup. KV rule storage is an optional alternative that **replaces** file-based loading:

| | File-based (default) | KV-based |
|---|---|---|
| **Rule source** | `rules/` directory | NATS KV bucket |
| **When rules load** | At startup (or SIGHUP reload) | Continuously via KV Watch |
| **Hot reload** | Requires SIGHUP signal | Automatic on any KV change |
| **Dynamic subjects** | Requires SIGHUP or restart for new subjects | Consumers/cron jobs created/removed automatically |
| **Best for** | Simple deployments, local dev | GitOps, multi-team, dynamic environments |

Both modes use the exact same YAML rule format. A rule that works from a file works identically from KV.

-----

## Configuration

Enable KV rule storage in your application config:

```yaml
kv:
  enabled: true
  buckets:
    - "device_status"

  rules:
    enabled: true             # Enable KV-based rule storage
    bucket: "rules"           # KV bucket name (default: "rules")
    autoProvision: false      # Auto-create the bucket if it doesn't exist
```

When `kv.rules.enabled` is `true`, the `rules/` directory is ignored. All rules come from the KV bucket.

### When to enable `autoProvision`

The default is `false`. Auto-provisioning only fires when the bucket does not yet exist — if the bucket is already present, the flag is a no-op and the existing bucket (with whatever settings it has) is used as-is.

| Setting | Use when |
|---------|----------|
| `autoProvision: false` | Strict GitOps / IaC workflows where bucket creation must go through Terraform, NACK CRDs, or an explicit `nats kv add` step that is reviewed alongside other infra changes. |
| `autoProvision: true` | First-run convenience. The application creates the bucket with JetStream defaults (history=1, no TTL, single replica, file storage; 64 MiB maximum on an account that requires a size, such as Synadia Cloud) on initial startup, and you tune it afterwards with `nats kv edit rules` (or `nats stream edit KV_rules` for the underlying stream). Safe to leave on in production — it never modifies an existing bucket. |

Most KV bucket settings (history, TTL, max bytes, replicas, storage tier) are mutable after creation, so `autoProvision: true` followed by a one-time `nats kv edit` is a perfectly valid bootstrap pattern.

This works with all features:
*   **Router**: NATS trigger rules are loaded from KV, consumers created dynamically.
*   **Gateway**: Both inbound (HTTP trigger) and outbound (NATS trigger + HTTP action) rules are loaded from KV. Inbound HTTP paths are handled via a catch-all handler that performs a fast path-existence check — unknown paths return `404` without body read or queue impact, matching file-mode behavior. See [02 Gateway — Path matching](./02-gateway.md#path-matching).
*   **Scheduler**: Schedule-triggered rules are loaded from KV. Cron jobs are rebuilt automatically when rules change — no restart or SIGHUP needed.

-----

## Pushing Rules

Use `rule-cli kv push` to upload rule files to the KV bucket:

```bash
# Push a single file
rule-cli kv push sensors/tank.yaml --url nats://localhost:4222

# Push all YAML files in a directory (non-recursive)
rule-cli kv push sensors/ --url nats://localhost:4222

# Push with credentials
rule-cli kv push rules/ --url nats://my-server:4222 --creds /path/to/user.creds

# Preview what would be pushed without writing
rule-cli kv push sensors/ --dry-run
```

If the bucket does not exist, `kv push` creates it with JetStream defaults, and a 64 MiB maximum if the account requires a size (independent of the server's `autoProvision` setting).

To go the other way, `rule-cli kv pull rules/` saves every key as `rules/<key>.yaml`, exactly as stored.

### KV Key Derivation

The KV key is the file name with its `.yaml` or `.yml` extension stripped. The key is derived relative to the directory being pushed (or, for a single file, the file's own directory), so the directory part never becomes part of the key:

| Command | File | KV Key |
|---|---|---|
| `rule-cli kv push routing.yaml` | `routing.yaml` | `routing` |
| `rule-cli kv push sensors/tank.yaml` | `sensors/tank.yaml` | `tank` |
| `rule-cli kv push alerts/` | `alerts/critical.yml` | `critical` |

`--dry-run` prints the `file -> key` mapping before anything is written.

> **Keep file names unique across directories.** `sensors/status.yaml` and `alerts/status.yaml` both push to the key `status`, so the second push overwrites the first.

### Directory Push Behavior

`rule-cli kv push <dir>` pushes all `*.yaml` and `*.yml` files in the given directory but **does not recurse** into subdirectories. To push a nested structure, push each directory separately:

```bash
rule-cli kv push sensors/   --url $NATS_URL
rule-cli kv push alerts/    --url $NATS_URL
rule-cli kv push webhooks/  --url $NATS_URL
```

-----

## Separate Rules Repository

Rules don't need to live in the same repository as your deployment. A dedicated rules repo keeps routing logic independent and lets domain teams own their rules without access to infrastructure code.

```
my-rules-repo/
├── sensors/
│   ├── tank.yaml
│   └── temperature.yaml
├── alerts/
│   └── critical.yaml
├── webhooks/
│   └── github.yaml
└── README.md
```

### GitOps Workflow

A typical CI/CD pipeline for a rules repository:

```yaml
# .github/workflows/deploy-rules.yml
name: Deploy Rules
on:
  push:
    branches: [main]

jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - name: Install rule-cli
        run: gh release download --repo skeeeon/rule-router --pattern '*_linux_amd64.tar.gz' --output - | tar -xz rule-cli
        env:
          GH_TOKEN: ${{ github.token }}

      - name: Lint Rules
        run: |
          ./rule-cli lint --rules sensors
          ./rule-cli lint --rules alerts
          ./rule-cli lint --rules webhooks

      - name: Test Rules
        run: ./rule-cli test --rules .

      - name: Push to KV
        run: |
          ./rule-cli kv push sensors/  --url ${{ secrets.NATS_URL }} --creds ${{ secrets.NATS_CREDS }}
          ./rule-cli kv push alerts/   --url ${{ secrets.NATS_URL }} --creds ${{ secrets.NATS_CREDS }}
          ./rule-cli kv push webhooks/ --url ${{ secrets.NATS_URL }} --creds ${{ secrets.NATS_CREDS }}
```

`gh release download` takes the latest release; name a tag, as in `gh release download v0.27.0`, to pin it. Lint the rule directories rather than `.`, because `lint` reads every YAML file below the path it is given, including this workflow.

-----

## How It Works

When KV rules are enabled, the application:

1. **Connects** to the configured KV bucket (or creates it if `autoProvision: true`).
2. **Watches** all keys using the NATS KV Watch API.
3. **Initial sync**: Loads all existing rules from the bucket. The application blocks until this completes.
4. **Live updates**: On any key put/delete, the rule set is hot-reloaded:
   - New rules are parsed, validated, and pushed to the processor.
   - New NATS trigger subjects get JetStream consumers created automatically.
   - When a rule is deleted or its trigger subject changes, the old subject's subscription stops, unless another rule still uses it. The durable consumer stays on the stream (other instances may share it), so remove it with `nats consumer rm` if you no longer need it.

### Scheduler Behavior

For the scheduler feature, KV rule changes trigger a cron job rebuild rather than subscription changes. When a KV key containing schedule rules is updated or deleted:

1. All existing KV-sourced cron jobs are removed.
2. New cron jobs are registered from the updated rule set.
3. The scheduler continues running — no restart, no gap in execution.

Jobs that are mid-execution when a rebuild occurs are not interrupted.

### Gateway Behavior

For the gateway feature, the inbound HTTP server registers a single catch-all handler at `/` rather than per-path handlers. On every request, the handler performs an O(1) path-existence check against the processor's current rule set:

1. Path is unknown → respond `404 Not Found` immediately (no body read, no queue enqueue).
2. Path is known → read body, canonicalize headers, enqueue for worker processing.

The check reads the same atomic rule set that `ReplaceKVRuleSet` updates on each KV change, so newly added paths are live as soon as the rule is loaded, and removed paths start 404ing on the next request. There is no race between rule updates and in-flight requests.

Outbound rules (NATS trigger + HTTP action) are handled by the shared `SubscriptionManager`: new trigger subjects get consumers and subscriptions created automatically; removed subjects have their subscriptions torn down when no other key still references them.

### Stream Refresh

On every KV update the application refreshes its JetStream stream list to pick up any newly created streams, then checks that each JetStream NATS trigger subject is covered by a stream. If one is not, **every rule under that key is rejected** (`stream validation failed, rejecting all rules for this key`) and the key is [refused](#when-a-key-is-refused). Create the stream, then push the key again. Core-transport triggers (`mode: core`, `reply: true`) need no stream and are not checked. Action subjects are only warned about, so an action may publish to a subject whose stream you create later.

### Validation

Rules pushed to KV go through the same validation pipeline as file-based rules:
- YAML parsing, which refuses a misspelled or unknown key
- Environment variable check: a KV rule may not use `${VAR_NAME}` (see below)
- Structural validation (trigger, conditions, action)
- KV field validation
- Stream subject validation

If any rule under a key fails validation, the whole key is refused. Every other key keeps working.

#### When a key is refused

A running router keeps the key's previous rules. **A router that starts or reloads afterwards runs nothing for that key**, because the bucket holds only the refused version. The router still starts, and `/ready` still returns `200`, so that one bad key does not stop the rest.

- The metric `rules_rejected` is the number of refused keys. [Alert on it](./12-observability.md#example-alerts).
- The log line names the key and the mistake, and `stillRunning` says `the previous version` or `nothing`.

Fix the rule and push it again, or delete the key. `rule-cli kv push` makes the same checks except the stream check, so a rule pushed with it is refused before it reaches the bucket.

**No `${VAR}` in KV rules.** File rules expand `${VAR}` from the router's environment; KV rules do not, because anyone who can write to the rule bucket could otherwise read that whole environment. A KV rule that uses `${...}` in a field that file rules would expand is rejected, and the error names the variable and the field (see [Environment Variables](./01-core-concepts.md#file-rules-only)). `rule-cli kv push` runs the same check, so the push fails locally before anything is uploaded. For a secret, store it in a KV bucket and reference it as `{@kv.bucket.key}` — that works in `hmac.secret` and in templated action fields (URL, method, payload, headers). A `{@kv...}` value is readable by anyone who can write rules, since a rule can copy it into a payload; that is by design, so keep only secrets meant for rules in that bucket.

-----

## Managing Rules with `nats` CLI

You can also manage rules directly with the `nats` CLI:

```bash
# Create the rules bucket (add --max-bucket-size if the account requires a
# maximum size, as Synadia Cloud does)
nats kv add rules

# Put a rule
nats kv put rules tank < sensors/tank.yaml   # the key `rule-cli kv push` would use

# Get a rule
nats kv get rules tank

# List all rule keys
nats kv ls rules

# Delete a rule
nats kv del rules tank

# Watch for changes (useful for debugging)
nats kv watch rules
```

-----

## `kv push` CLI Reference

```
Usage:
  rule-cli kv push <file-or-dir> [flags]

Flags:
  -b, --bucket string   KV bucket name (default "rules")
      --creds string    NATS credentials file
      --dry-run         Show what would be pushed without writing
  -h, --help            help for push
  -s, --url string      NATS server URL (default "nats://localhost:4222")
```
