# Stability and the 1.0 Contract

This page lists what your rules, scripts and dashboards can depend on. It takes effect with v1.0.0. Until then a minor version can break any of it, and the [CHANGELOG](https://github.com/skeeeon/rule-router/blob/main/CHANGELOG.md) says so under "Breaking changes".

---

## What "stable" means

From v1.0.0, `rule-router`, `nats-auth-manager` and `rule-cli` follow semantic versioning, with one version number for all three:

- **A minor or patch release only adds.** It can add a rule field, a function, a config key, a metric or a command. It does not remove or rename one, change what it means, or change its default.
- **A major release can break a surface**, and the CHANGELOG says how to migrate.
- **A security fix can break a surface in any release.** The CHANGELOG says so at the top of that release.

Upgrade the router before you use a new rule field. An older router refuses a rule with a field it does not know, because running it without that part could do the wrong thing.

---

## The stable surfaces

| Surface | What is stable | Reference |
|---------|----------------|-----------|
| Rules | The YAML fields of triggers, conditions and actions, the operators, and that a rule that loads and runs today does the same after a minor upgrade | [Core Concepts](./01-core-concepts.md), [Array Processing](./05-array-processing.md) |
| Templates | The `{field}` syntax, the `@` variables and functions, and which values are escaped or refused in a payload, a subject and a URL | [System Variables](./04-system-variables.md) |
| Delivery | When a message is ACKed, NAK'd or terminated, for each kind of trigger, and that a trailing throttle is at-most-once | [Gateway](./02-gateway.md), [Dead-letter behavior](./11-configuration.md#dead-letter-behavior), [Trailing mode](./01-core-concepts.md#trailing-mode) |
| Durable consumer names | The name made from `consumerPrefix` and the trigger subject. A different name would start a new consumer and lose the old one's position | [Configuration](./11-configuration.md#natsconsumers--jetstream-pull-consumers) |
| Inbound HTTP | The status codes, and the HMAC schemes | [Gateway](./02-gateway.md), [Security](./07-security.md) |
| Configuration | The key names, their meaning and defaults, and the `RR_` and `AUTH_MGR_` variables | [Configuration](./11-configuration.md), [Auth manager](../cmd/nats-auth-manager/README.md) |
| KV rule store | One YAML rule file for each key, and that a key that fails validation keeps its previous rules | [KV Rule Store](./08-kv-rule-store.md) |
| Stored tokens | The auth manager writes the bare token string under `kvKey` | [Auth manager](../cmd/nats-auth-manager/README.md) |
| Commands | The `--config`, `--rules` and `--version` flags, that `SIGHUP` reloads file rules, and the `rule-cli` command names, flags, exit status and JSON output | [Configuration](./11-configuration.md#how-config-is-loaded), [rule-cli](../cmd/rule-cli/README.md) |
| Rule tests | The test directory layout and file names that `rule-cli test` reads | [rule-cli](../cmd/rule-cli/README.md) |
| Metrics and health | The metric names, types and labels, and `/health` and `/ready` on the metrics port | [Metrics & Observability](./12-observability.md) |
| Service discovery | The names `rule-router` and `nats-auth-manager`, and the metadata keys | [Service discovery](./12-observability.md#service-discovery) |

---

## What is not part of the contract

- **The Go packages.** They are all under `internal/`. The programs are the product.
- **The rule builder web page**, its WebAssembly engine, and the wording of what `rule-cli` prints for people.
- **Log lines and error text.** Alert on metrics instead.
- **The value of a generated `Nats-Msg-Id`.** That a redelivery carries the same one is stable, until you edit the rule or upgrade the router.
- **Throughput.** The benchmarks describe one version on one machine.
