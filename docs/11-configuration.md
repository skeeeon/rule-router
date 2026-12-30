# Configuration Reference

This is the canonical reference for the `rule-router` application config — every section, field, default, and validation bound. Rules themselves are documented separately (see [01 Core Concepts](./01-core-concepts.md)); this page covers the *server* config that controls connections, features, and runtime behavior.

The companion `nats-auth-manager` binary uses its own config file (`config/auth-manager.yaml`); see the [Auth Manager README](../cmd/nats-auth-manager/README.md).

---

## How config is loaded

Config is resolved through [Viper](https://github.com/spf13/viper) by merging two sources, in increasing order of precedence:

1. **Config file** — YAML, passed with `--config` (e.g. `config/rule-router.yaml`).
2. **Environment variables** — prefix `RR_`, with `.` replaced by `_` (e.g. `RR_NATS_URLS`, `RR_HTTP_SERVER_ADDRESS`).

No config key is bound to a command-line flag. The binary's only flags are:

| Flag | Default | Description |
|------|---------|-------------|
| `--config` | `config/rule-router.yaml` | Path to the config file. |
| `--rules` | `rules` | Rules directory (searched recursively for `.yaml`/`.yml`). Ignored when `kv.rules.enabled` is true. |
| `--version` | — | Print the version and exit. |

The config is read once at startup. A SIGHUP reloads rules, not config — config changes need a restart.

The canonical file is `config/rule-router.yaml`. The legacy per-feature files (`config/http-gateway.yaml`, `config/rule-scheduler.yaml`) are still valid — they are just the same schema with a different `features` block.

The config file is **optional**: if `config/rule-router.yaml` doesn't exist, the app runs entirely from defaults plus environment variables. A path you pass with `--config` must exist, so a typo can't start the app on defaults. After merging, defaults are applied for any unset field and the whole config is validated; an invalid value aborts startup with a descriptive error.

### Environment variable overrides

Every setting has an environment variable, whether or not the key is in the file: `RR_`, then the key in upper case with `.` replaced by `_`. An empty variable is ignored. `RR_KV_BUCKETS` takes bucket names only and replaces the file's list; a `keyFilter` needs the file.

```bash
RR_CODE=RR-01
RR_FEATURES_GATEWAY=true
RR_NATS_URLS="nats://a:4222,nats://b:4222"   # comma-separated → slice
RR_KV_BUCKETS="device_status,customer_data"  # names only, each watching all keys
RR_LOGGING_LEVEL=debug
RR_METRICS_ADDRESS=":9090"
RR_NATS_CONSUMERS_ACKWAITTIMEOUT=45s
```

---

## `code` — Thing code

Optional. On Stone-Age.io, the code of the Thing this instance runs as, such as `RR-01`. [Service discovery](./12-observability.md#service-discovery) then carries it as metadata `code`, the key the console uses to show a running service on its Thing. Letters, digits, dashes and underscores only; anything else fails at load. Off the platform, leave it out.

```yaml
code: RR-01
```

---

## `features` — feature selection

Controls which of the three features run in this process. Multiple may be enabled at once; they share the NATS connection, rule engine, metrics endpoint, and KV state.

```yaml
features:
  router: true
  gateway: false
  scheduler: false
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `router` | bool | `true` *(see note)* | NATS-to-NATS routing. |
| `gateway` | bool | `false` | Bidirectional HTTP↔NATS integration. Enabling this starts the inbound HTTP server. |
| `scheduler` | bool | `false` | Cron-based scheduled publishing. |

> **Backward-compat default:** if **no** `features` block is present at all, `router` defaults to `true`. If you specify *any* feature, you must explicitly enable the ones you want. **At least one feature must be enabled** or startup fails.

---

## `nats` — connection & JetStream

```yaml
nats:
  urls:
    - nats://localhost:4222
  # Authentication — specify at most ONE method
  # username: "..."
  # password: "..."
  # token: "..."
  # nkeySeedFile: "/path/to/nkey.seed"
  # credsFile: "/path/to/user.creds"
  tls:
    enable: false
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `urls` | []string | `["nats://localhost:4222"]` | One or more NATS server URLs. Env override is comma-separated. At least one required. |
| `username` / `password` | string | — | User/password auth. |
| `token` | string | — | Token auth. |
| `nkeySeedFile` | string | — | Path to an NKey seed file. |
| `credsFile` | string | — | Path to a `.creds` file. Must exist at load time or startup fails. |

> **At most one** authentication method may be set (`username`, `token`, `nkeySeedFile`, `credsFile`). Setting more than one is a validation error. `password` is paired with `username` and does not count as a separate method.

> **Permissions:** besides the subjects your rules use, the credential should be allowed to subscribe to `$SRV.>` and publish replies to the requester's inbox (`_INBOX.>`, or `allow_responses`) for [service discovery](./12-observability.md#service-discovery). Without them everything else works; the process just is not listed, and the server's refusals are logged as `NATS asynchronous error`.

### `nats.tls`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enable` | bool | `false` | Enable TLS for the NATS connection. |
| `certFile` | string | — | Client certificate (mutual TLS). If set, `keyFile` is required. |
| `keyFile` | string | — | Client key. If set, `certFile` is required. |
| `caFile` | string | — | CA bundle to verify the server. |
| `insecure` | bool | `false` | Skip server certificate verification. Development only. |

### `nats.consumers` — JetStream pull consumers

Used by the **router** and **gateway** features (for NATS-triggered rules).

```yaml
nats:
  consumers:
    consumerPrefix: "rule-router"
    workerCount: 64          # fetchBatchSize and maxAckPending follow it
    fetchTimeout: 5s
    ackWaitTimeout: 30s
    maxDeliver: 3
    deliverPolicy: "new"
    replayPolicy: "instant"
```

| Field | Type | Default | Bounds / valid values | Description |
|-------|------|---------|------------------------|-------------|
| `consumerPrefix` | string | `"rule-router"` | — | Prefix for generated durable consumer names. Give each app a unique prefix when several share a stream. The rest of the name is the trigger subject (`sensors.*` → `rule-router-sensors-wildcard`), plus a short hash when another subject would read the same, as with `a-b` and `a.b`. |
| `workerCount` | int | `64` | `1`–`2500` | Parallel workers per subscription, and the one knob for how many messages a subscription keeps in flight. Each worker waits on a synchronous publish (or outbound HTTP call), so throughput ≈ workers ÷ round-trip time. See [Running far from NATS](#running-far-from-nats). |
| `fetchBatchSize` | int | 4 × `workerCount` | `1`–`10000` | Messages the consumer buffers per subscription. It asks for more once half the buffer is gone, so 4× workers brings two messages per worker each round trip. Set it only to buffer less: a buffered message's ack-wait clock is already running while it waits behind about four actions per worker, so with actions slower than about `ackWaitTimeout` ÷ 5 (6s at the default), lower this or raise `ackWaitTimeout`. |
| `fetchTimeout` | duration | `5s` | `> 0` | Pull fetch timeout. |
| `maxAckPending` | int | 4 × (`fetchBatchSize` + `workerCount`) | `1`–`100000` | Max unacknowledged messages per consumer. One instance holds its buffer plus one message in each worker (`fetchBatchSize` + `workerCount`, 320 at the defaults). The limit belongs to the consumer, so instances sharing one (same `consumerPrefix`) share it. The default leaves room for four. For more, set it to instances × (`fetchBatchSize` + `workerCount`). Set lower and workers sit idle waiting for the server. |
| `ackWaitTimeout` | duration | `30s` | — | Time JetStream waits for an ACK before redelivering. Also the deadline for a message's actions, HTTP retries included — actions still running when it expires are cancelled and the message is NAK'd. |
| `maxDeliver` | int | `3` | `≥ 1` | Max delivery attempts before JetStream stops redelivering (see [Dead-letter behavior](#dead-letter-behavior)). |
| `deliverPolicy` | string | `"new"` | `all`, `new`, `last` | Where a new consumer starts reading. |
| `replayPolicy` | string | `"instant"` | `instant`, `original` | Replay pacing. |

#### Which stream a trigger reads from

The router finds the stream for each JetStream trigger by its subject. The stream that owns the subject always wins; a mirror or sourced stream is used only when no primary stream in the account captures the subject. Adding a mirror therefore never moves an existing consumer off its primary. If the stream captures only part of a wildcard trigger, the router starts and logs a warning.

#### Running far from NATS

Each worker waits one round trip to NATS per message, so a subscription handles about `workerCount ÷ RTT` messages per second, up to whatever the router's CPU and the NATS server can sustain. Next to the server, the default of 64 is already fast. On an 8-core test machine it gave about 16k msg/s, and 512 workers reached that machine's ceiling of about 24k. Across a WAN, 64 isn't enough: at 100 ms RTT, 64 workers handle about 600 msg/s.

Raise `workerCount` to the rate you need × the RTT in seconds, with some headroom. For example, 5,000 msg/s at 150 ms needs about 750 workers. Workers are cheap goroutines that spend their time waiting. `fetchBatchSize` and `maxAckPending` follow automatically, so `workerCount` is the only setting to change.

Measured with the benchmark harness through a proxy adding 100 ms RTT:

| `workerCount` | Throughput |
|---|---|
| 64 (default) | ~600 msg/s |
| 1000 | ~9,300 msg/s |
| 2500 (maximum) | ~18,400 msg/s |

Each message still takes at least a round trip or two end to end, so latency stays around 1–2× RTT whatever you set. For the lowest latency, run the router next to its NATS server.

#### Shared limit across instances

On shutdown and on rule reload, each subscription NAKs the messages still in its buffer so another instance can take them right away. They don't hold `maxAckPending` slots until `ackWaitTimeout` expires. A crash can't do this, so its buffered messages wait out the ack window.

Watch the limit with `nats consumer info <stream> <consumer>`. If `Ack Pending` stays at or near `Max Ack Pending` while `Unprocessed` grows, either more than four instances share the consumer and `maxAckPending` wasn't raised, or the actions can't keep up.

### `nats.connection`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `maxReconnects` | int | `-1` | Reconnect attempts; `-1` = infinite. |
| `reconnectWait` | duration | `50ms` | Delay between reconnect attempts. |

Both apply once connected. At startup the router waits for as long as no server can be reached, trying again after 2 seconds and then at growing intervals of up to 15 seconds. Any other failure, such as rejected credentials or a TLS error, ends startup with an error after 10 attempts.

### `nats.publish` — action publishing

Controls how NATS *actions* publish their output.

```yaml
nats:
  publish:
    mode: jetstream
    ackTimeout: 5s
    maxRetries: 3
    retryBaseDelay: 50ms
```

| Field | Type | Default | Valid values | Description |
|-------|------|---------|--------------|-------------|
| `mode` | string | `"jetstream"` | `jetstream`, `core` | `jetstream` = reliable (waits for stream ACK); `core` = fire-and-forget, lowest latency, no delivery guarantee. |
| `ackTimeout` | duration | `5s` | — | JetStream publish-ACK timeout (`jetstream` mode). |
| `maxRetries` | int | `3` | — | Publish retry attempts on failure (`jetstream` mode). |
| `retryBaseDelay` | duration | `50ms` | — | Base delay for publish-retry backoff. |

> **Per-rule override:** a NATS action may set its own `mode: jetstream | core` to override this global default for that action only (see [Core Concepts — NATS Action](./01-core-concepts.md#3-actions-the-then)). The other knobs (`ackTimeout`, `maxRetries`, `retryBaseDelay`) always come from this config. Similarly, a NATS *trigger* may set `mode: core` to consume via a plain core subscription instead of a JetStream consumer.

---

## `http` — gateway server & shared HTTP client

The `http` block is used when **gateway** is enabled (inbound server + outbound client) and when **scheduler** is enabled (outbound client only, for HTTP actions).

### `http.server` — inbound HTTP server (gateway only)

```yaml
http:
  server:
    address: ":8080"
    readTimeout: 30s
    writeTimeout: 30s
    idleTimeout: 120s
    maxHeaderBytes: 1048576
    shutdownGracePeriod: 30s
    inboundWorkerCount: 64
    inboundQueueSize: 1000
```

| Field | Type | Default | Bounds | Description |
|-------|------|---------|--------|-------------|
| `address` | string | `":8080"` *(when gateway enabled)* | required if gateway | Listen address. |
| `readTimeout` | duration | `30s` | `≥ 0` | Max time to read the request. |
| `writeTimeout` | duration | `30s` | `≥ 0` | Max time to write the response. **Must exceed the largest request/reply bridge `timeout`** or a slow reply gets cut off — see [02 Gateway](./02-gateway.md#requestreply-synchronous-responses-and-the-httpnats-bridge). |
| `idleTimeout` | duration | `120s` | — | Keep-alive idle timeout. |
| `maxHeaderBytes` | int | `1048576` (1 MB) | — | Max request header size. |
| `shutdownGracePeriod` | duration | `30s` | — | Time allowed to drain in-flight requests on shutdown. |
| `inboundWorkerCount` | int | `64` | `1`–`2500` | Workers draining the fire-and-forget webhook queue. |
| `inboundQueueSize` | int | `1000` | `1`–`100000` | Buffered webhook queue depth. A full queue returns `503` on non-synchronous routes. |

Inbound request bodies are hard-capped at **10 MB**; a larger request gets a `413` and no rule runs. This is a fixed safeguard, not configurable.

> **TLS / HTTPS:** the inbound server speaks **plain HTTP only** — there are no `tls` fields here by design. Terminate TLS at a reverse proxy or load balancer (nginx, Caddy, Envoy, an ALB/NLB, an ingress controller) in front of the gateway. See [02 Gateway — TLS termination](./02-gateway.md#tls--https-termination).

### `http.client` — outbound HTTP client (gateway + scheduler)

```yaml
http:
  client:
    timeout: 30s
    maxIdleConns: 256
    maxIdleConnsPerHost: 64
    idleConnTimeout: 90s
    tls:
      insecureSkipVerify: false
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `timeout` | duration | `30s` | Per-request timeout for outbound HTTP actions. |
| `maxIdleConns` | int | `256` | Connection-pool size across all hosts. |
| `maxIdleConnsPerHost` | int | `64` | Idle connections kept per host. Keep ≥ `workerCount` when many workers call one host, or the extra calls open new connections each time. |
| `idleConnTimeout` | duration | `90s` | How long an idle connection is kept. |
| `tls.insecureSkipVerify` | bool | `false` | Skip certificate verification on outbound calls. **Development / trusted-internal only.** |

---

## `kv` — Key-Value store

```yaml
kv:
  enabled: false
  buckets: []
  rules:
    enabled: false
    bucket: "rules"
    autoProvision: false
  localCache:
    enabled: false
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `false` | Enable KV integration (required for `{@kv.*}` lookups and KV rule storage). |
| `buckets` | list | `[]` | Buckets to make available. Each entry is a plain string (watch all keys) or an object with `name` + `keyFilter`. Duplicate names are rejected. |
| `localCache.enabled` | bool | `true` when `kv.enabled` *(see note)* | In-memory KV cache (~25× faster lookups). |

> **`localCache` default:** when `kv.enabled: true` and you do **not** explicitly set `kv.localCache.enabled`, it defaults to **`true`**. Set it to `false` explicitly to disable.

### Bucket entry formats

```yaml
kv:
  buckets:
    - "device_status"               # string → watch all keys
    - name: "customer_data"         # object → optional key filter
      keyFilter: "region-us.>"
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `name` | string | — | Bucket name (required, non-empty). |
| `keyFilter` | string | `">"` | NATS-style key filter; `>` watches all keys. |

### `kv.rules` — KV-based rule storage

When enabled, rules load from a NATS KV bucket instead of the `rules/` directory, with automatic hot-reload. See [08 KV Rule Store](./08-kv-rule-store.md).

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `false` | Load rules from KV instead of files. |
| `bucket` | string | `"rules"` | KV bucket holding rules. Required (non-empty) when enabled. |
| `autoProvision` | bool | `false` | Create the bucket with JetStream defaults (64 MiB maximum if the account requires a size) if it doesn't exist. No-op if the bucket already exists. |

---

## `security.verification` — NATS signature verification

NKey-based payload signature checks. See [07 Security](./07-security.md).

```yaml
security:
  verification:
    enabled: false
    publicKeyHeader: "Nats-Public-Key"
    signatureHeader: "Nats-Signature"
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `false` | Enable signature verification (`{@signature.*}` variables). |
| `publicKeyHeader` | string | `"Nats-Public-Key"` | Header carrying the signer's NKey public key. |
| `signatureHeader` | string | `"Nats-Signature"` | Header carrying the Base64 Ed25519 signature. |

---

## `logging`

```yaml
logging:
  level: info
  encoding: json
  outputPath: stdout
```

| Field | Type | Default | Valid values | Description |
|-------|------|---------|--------------|-------------|
| `level` | string | `"info"` | `debug`, `info`, `warn`, `error` | Log verbosity. `debug` logs each rule evaluated, throttle suppressions, and template variables that did not resolve — useful for triaging non-firing rules (it does not log each condition's result). |
| `encoding` | string | `"json"` | `json`, `console` | Output format. |
| `outputPath` | string | `"stdout"` | `stdout`, `stderr`, or a file path | Log destination. |

---

## `metrics`

```yaml
metrics:
  enabled: true
  address: :2112
  path: /metrics
  updateInterval: 15s
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `false` | Start the Prometheus metrics server (which also serves `/health` and `/ready`). The address/path/interval defaults below apply **only when enabled**, so `enabled: true` (or `RR_METRICS_ENABLED=true`) on its own is enough. |
| `address` | string | `":2112"` | Metrics server listen address. |
| `path` | string | `"/metrics"` | Metrics endpoint path. |
| `updateInterval` | duration string | `"15s"` | How often system gauges (goroutines, memory) refresh. Must parse as a Go duration. |
| `pprof` | bool | `false` | Mount Go's `net/http/pprof` under `/debug/pprof/` on this server (env `RR_METRICS_PPROF`). For profiling only — never on a port reachable from outside. `bench/run.sh` turns it on with `PROFILE=file`. |

Full metric catalogue and health-check details are in [12 Observability](./12-observability.md).

---

## `forEach`

```yaml
forEach:
  maxIterations: 100
```

| Field | Type | Default | Bounds | Description |
|-------|------|---------|--------|-------------|
| `maxIterations` | int | `100` | `0`–`10000` | Max array length a `forEach` action accepts. `0` = unlimited (use with caution). The hard ceiling enforced at load is **10000**. |

When an array exceeds the limit, the `forEach` action **fails for that message** and generates no actions; the error `forEach array exceeds limit` is logged and `template_operations_total{status="error"}` increments. Nothing is truncated. See [05 Array Processing](./05-array-processing.md#performance--limits).

---

## Complete annotated example

```yaml
# Single process running router + gateway, KV-backed rules, metrics on.
code: RR-01          # optional: the Thing code on Stone-Age.io
features:
  router: true
  gateway: true
  scheduler: false

nats:
  urls:
    - nats://nats-1:4222
    - nats://nats-2:4222
  credsFile: /etc/nats/creds/rule-router.creds
  tls:
    enable: true
    caFile: /etc/ssl/nats/ca.pem
  consumers:
    consumerPrefix: rule-router
    workerCount: 128           # more than default: replicated JetStream acks are slower
    maxDeliver: 5
  publish:
    mode: jetstream
    ackTimeout: 5s

http:
  server:
    address: ":8080"
    writeTimeout: 30s          # keep > any bridge timeout
    inboundWorkerCount: 128
    inboundQueueSize: 5000
  client:
    timeout: 15s

kv:
  enabled: true
  buckets:
    - device_status
  rules:
    enabled: true
    bucket: rules
    autoProvision: false
  localCache:
    enabled: true

security:
  verification:
    enabled: true

logging:
  level: info
  encoding: json
  outputPath: stdout

metrics:
  enabled: true
  address: :2112
  path: /metrics
  updateInterval: 15s

forEach:
  maxIterations: 500
```

---

## Dead-letter behavior

There is no dedicated dead-letter *subject*. Delivery semantics are governed entirely by JetStream and `nats.consumers.maxDeliver`:

- A message that **panics** during processing is **terminated** (`msg.Term()`) immediately so it cannot loop.
- A message that **fails** processing is **NAK'd with a 5-second delay** and redelivered until `maxDeliver` is reached, after which JetStream stops redelivering it. The delay gives a briefly unavailable downstream time to recover, so a retry isn't wasted against it milliseconds after the first failure. A failure caused by shutdown cancelling the actions is NAK'd with no delay.
- A message whose failed actions **all failed permanently** (an outbound 4xx other than 408/429) is **terminated** rather than NAK'd — redelivery would fail the same way.
- A message whose action **cannot be built** (the payload is not valid JSON, or a subject value is not a single token) is not redelivered, because it would fail the same way again. The reason is logged as `failed to process action`.
- Payloads that are not JSON but are valid UTF-8 are evaluated as a raw string (`{@value}`) rather than rejected. A payload that is neither fails evaluation and is NAK'd like any other failure, so it is redelivered until `maxDeliver`.

### Duplicate publishes

Redelivery is at-least-once, so the same NATS action can be published more than once: after a NAK, after a crash before the ack, or when a publish retry follows a lost ack. For rules with a JetStream trigger, the router sets a `Nats-Msg-Id` header on each NATS action, built from the source message's stream and sequence plus a hash of the rule's definition (and the element index for `forEach`). The output stream then drops a repeat as a duplicate, so it stores the message once.

- Deduplication only works within the output stream's duplicate window (`duplicate_window`, 2 minutes by default). A redelivery later than that is stored again. Keep the window longer than `(ackWaitTimeout + 5s) × maxDeliver`, where the 5s is the redelivery delay after a failure.
- Editing a rule changes its hash, so a message redelivered across the edit can be stored twice. That's a duplicate, never a lost message.
- A rule that sets its own `Nats-Msg-Id` header keeps it. NATS header names are case-sensitive, so it must be spelled exactly like that.
- Core-mode, HTTP-triggered and scheduled rules get no generated ID, because there's no source message sequence to tie it to. HTTP actions are never deduplicated.

To inspect messages that exhaust delivery, use JetStream's advisory subjects (`$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.>`) or raise `maxDeliver` and a stream-level retention policy. See [10 Troubleshooting](./10-troubleshooting.md).
