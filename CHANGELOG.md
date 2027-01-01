# Changelog

## [Unreleased]

## [1.0.0-rc.2] - 2026-12-31

**Check your rules before you upgrade.** The router now refuses a rule that `rule-cli lint` refuses. For files, run `rule-cli lint --rules rules`: a router with a bad file does not start, and names the mistake. For the KV rule store, run `rule-cli kv pull rules/`, then the same `lint`: a bad key stops running at the upgrade. Rules pushed with `rule-cli kv push` from v0.28.0 or later are already checked.

This is a release candidate, for testing. Only bug fixes go in between it and 1.0.0. The `latest` images stay on v0.30.0. Please [report what breaks](https://github.com/skeeeon/rule-router/issues).

### Breaking changes
- **The router refuses a misspelled or unknown key in a rule.** It used to ignore it, so `condtions:` left a rule with no conditions, and it fired on every message. It also refuses `recent` without a unit, and `in` or `not_in` without a list, which gave the same answer for every message.
- **An older router refuses a rule that uses a newer field**, from this version on. Upgrade the router first.

### Improvements
- **`rules_rejected`** is the number of keys in the KV rule bucket whose newest version was refused. [Alert on it](https://github.com/skeeeon/rule-router/blob/main/docs/12-observability.md#example-alerts): a router that restarts runs nothing for such a key, and the rest keep working.

### Fixes
- **The log no longer says a refused KV key keeps its previous rules when it has none.** `stillRunning` says `the previous version` or `nothing`.

## [1.0.0-rc.1] - 2026-12-31

**This is a release candidate, for testing.** The programs work as in v0.30.0, and there is nothing to do. Only bug fixes go in between it and 1.0.0. The `latest` images stay on v0.30.0. Please [report what breaks](https://github.com/skeeeon/rule-router/issues).

### Documentation
- **What 1.0 keeps stable** is written down in [docs/14-stability.md](https://github.com/skeeeon/rule-router/blob/main/docs/14-stability.md).
- **A trailing throttle loses an action that still fails after its retries.** That is not new, but the docs only named a crash. Alert on `throttle_deferred_total{outcome="error"}`.

## [0.30.0] - 2026-12-29

### Improvements
- **`rule-router` waits for NATS at startup, and after a SIGHUP reload.** It used to exit after about 18 seconds without a server, which left the restart to a supervisor, and Nex stops restarting after the third exit. It now keeps trying, at most 15 seconds apart, and `/ready` returns `503` meanwhile. Rejected credentials and TLS errors still end startup after 10 attempts.
- **`nats-auth-manager` waits for NATS at startup too**, in the same way. It used to exit at the first failed connection.
- **`RR_KV_BUCKETS` sets the KV buckets** as a comma-separated list of names, so an instance that uses `{@kv...}` needs no config file. It replaces the file's list. A `keyFilter` still needs the file.
- **A guide to running on Nex**, the NATS execution engine: [docs/13-nex.md](https://github.com/skeeeon/rule-router/blob/main/docs/13-nex.md).

## [0.29.0] - 2026-12-27

### Improvements
- **The rules bucket can be created on Synadia Cloud**, by the router and by `rule-cli kv push`. An account that refuses a bucket without a maximum size gets one of 64 MiB. Everywhere else the bucket still has no limit.

### Fixes
- **The web rule builder no longer runs with an old engine.** After an update, a browser could keep using its cached `tester.wasm`, and `npm run build` packaged whatever copy was on the disk. The page then said "tester.wasm is older than this page" and checked nothing. The build now makes the engine itself, and each build gives it a new address.
- **The web rule builder says when it is still loading the engine.** On a slow connection it showed no test result and no reason, and said a new rule was accepted before it was checked.

## [0.28.0] - 2026-12-24

### Breaking changes
- **A JSON payload that does not render as valid JSON is no longer published.** `"card": {card_value}` with no `card_value` used to publish `"card": ,`. The action now fails with a log line that names the rule. Quote any variable the sender may leave out: `"card": "{card_value}"`. A text field that itself holds JSON, inserted without quotes, fails too; objects and arrays in the message still work.
- **A value in an action's subject must be a single token.** If it contains a dot, `*`, `>` or a space, the action fails. `{@subject}` still keeps its dots, but a value from KV may not contain any either. Check rules that put free text or names in a subject. The GitHub examples did this with the repository name, which can contain dots; they now publish to `github.push` and `github.pr.opened`, and the name is in the payload.
- **An HTTP action's scheme and host may not contain `{variables}`.** `https://{host}/x` and `{@kv.config.api:url}/x` are rejected when the rule loads, and a KV rule that uses one is rejected when the router starts, so check the bucket before upgrading. Write the host out, or use `${API_BASE_URL}` in a file rule.
- **Values in an HTTP action's URL are percent-encoded.** A variable that holds several path segments or a whole query string no longer works; use one variable for each segment or query value. Remove any encoding the sender already does, or the value is encoded twice.
- **`rule-cli lint` and `kv push` fail on mistakes the router loads silently**: a misspelled or unknown key (`condtions:` leaves a rule with no conditions), `recent` without a unit, and `in` or `not_in` without a list. The router itself still loads such files. A pipeline that runs `lint` may start failing; each failure is a rule that does not do what it says.

### Improvements
- **`rule-cli` can test schedule rules.** `check` fires one without a message, `test` runs the suites `scaffold` writes for them, and `check` gains `--time`, `--path` and `--method`.
- **`rule-cli kv pull`** saves a bucket's rules as files.
- **The `rule-cli new` wizard covers every option**: your own payload, passthrough, merge, headers, throttle and retry. It used to write a fixed payload.
- **The web rule builder is now a YAML editor**, with a live test beside it, instead of a form. It keeps your comments and formatting, suggests keys and variables as you type, and adds rules from templates and options from a menu. The engine checks each file as you write, with the same checks as `rule-cli lint`, and a file the router would not load is not pushed. It also opens files from your computer, keeps what is open when it loads more, and tests schedule rules, plain-text and form messages. Rules saved in the browser by the old form are converted.

### Fixes
- **A message can no longer change which server or path an HTTP action calls.** Values went into the URL as they were, so one containing `/`, `?` or `&` could change the path or add parameters, and with a variable in the host it could redirect the request, headers included, to another server. Values are now encoded, and one that makes a path segment `.` or `..` fails the action.
- **Text from a message can no longer break or change a JSON payload.** Values were inserted as they were, so a quote in a field produced invalid JSON, and a crafted value such as `x","level":"critical` could override a field the rule had set. Text is now escaped. Payloads that are not JSON are unchanged. This applies to NATS, HTTP and `respond` actions, `merge` and `forEach`.
- **The web rule builder no longer changes or breaks rules it opens.** The form dropped condition groups more than two levels deep, turned text such as `"007"` into a number, and wrote invalid YAML for a value starting with `@` or `-`.
- **The web rule builder no longer copies headers between rules.** Selecting another rule still showed the first one's headers, and editing them there wrote their values, credentials included, into the second rule. Check rules with headers that were edited in the builder.
- **Conditions with `recent`, and with `in` from the wizard, work.** The web builder asked for `recent` in seconds, and the `rule-cli new` wizard wrote `in` as one string; neither rule could ever match. Run `rule-cli lint` to find them.
- **A synchronous route returns `500` when its response cannot be built**, instead of the `404` that means no condition matched.
- **`rule-cli check`, `rule-cli test` and the web tester show why an action failed** instead of reporting that the rule did not match.
- **Examples that could not work are corrected.** Some examples in the documentation, `rules/` and the `rule-cli` templates loaded but could never produce a usable message: the GitHub push template read a `size` field GitHub does not send, the PagerDuty one posted to an endpoint that rejects its payload, the geocoding service used a street address as a KV key, and the form webhook left ids unquoted. The auth manager's OAuth2 example no longer names Stripe, which does not support the client-credentials grant; `docker-compose.yml` passes `OAUTH_CLIENT_ID` and `OAUTH_CLIENT_SECRET` in place of the `STRIPE_*` names.

## [0.27.0] - 2026-12-22

### Breaking changes
- **`debounce` is no longer accepted**; the block has been called `throttle` since it was renamed. A rule that still uses it fails to load, with an error naming the place to change. The settings inside are the same. A KV rule that uses it is rejected when the router starts, so check the bucket before upgrading.
- **Some durable consumers are renamed.** `a.b` and `a-b` produced the same consumer name, so the second rule took over the first one's consumer and the first stopped getting its messages. Names that could clash now end in a short hash. This affects trigger subjects containing `-` or a space, the literal word `wildcard`, or a `multi` token followed by `*`; other consumers keep their names. A renamed consumer starts at `deliverPolicy`: with the default `new`, messages still pending on the old one are not processed. Before upgrading, let those consumers drain. Afterwards remove the old ones with `nats consumer rm`. Subjects containing `/`, which could not be consumed at all, now work.
- **`deliverPolicy: by_start_time` and `by_start_sequence` are removed.** They passed validation but never worked, because there was no setting for where to start. Validation now rejects them.
- **Every `RR_*` variable works, whether or not its key is in the config file.** Only 16 did before. A variable that is set today but ignored will take effect, so check the environment before upgrading. Lists of objects (`kv.buckets`) still need the file.

### Improvements
- **The config file is optional**, as the documentation already said. Without `config/rule-router.yaml` the router runs on defaults and `RR_*` variables. A path given with `--config` must still exist, so a typo can't start the router on defaults.

### Fixes
- **KV keys resolve the same way in conditions as in payloads.** Conditions had their own resolver that knew only message fields, `{@subject}` and time variables. A key built from anything else, such as `{@kv.access_control.{@signature.pubkey}:active}`, `{@msg.*}`, `{@header.*}` or `{@query.*}`, worked in a payload but was always missing in a condition. `eq` never matched, and **`not_exists` always did, even when the key was there**. Review any deny rule that relies on one. Conditions and templates now share one resolver.
- **Values from a message are no longer expanded as templates.** A field whose value was `{other}` and was used in a KV key had `{other}` looked up in turn, so a sender could choose which key was read. Nested variables are now expanded exactly once. A value containing `:` no longer resolves inside a KV reference, because it could only have selected a different JSON path.
- **Overlapping file rules fire once per message.** With rules on both `sensors.>` and `sensors.temp`, a message on `sensors.temp` ran both rules twice, once for each subscription. JetStream's duplicate window hid the repeat for NATS actions only; HTTP actions and core-mode rules really ran twice. A subscription now runs only the rules declared on its own subject, as KV rules already did.
- **A leading throttle no longer cancels the retry of a failed action.** The first attempt opened the window, so the redelivery was suppressed and acknowledged, and the message was lost. A failed action now reopens the window (action and trigger throttles, all features). A throttle therefore no longer limits attempts against an endpoint that is failing; `maxDeliver` and the HTTP retry settings do.
- **The stream that owns a subject is always preferred over a mirror or sourced copy.** Memory-backed streams used to win, so adding a memory mirror moved the consumer to it at the next restart and stranded whatever was pending. **Upgrade note:** if a consumer currently reads from a mirror while the primary is in the same account, it moves to the primary. The new consumer starts at `deliverPolicy`, so let the old one drain first.
- **Stream coverage checks follow NATS wildcard rules.** `sensors.>` never captures plain `sensors`, so a trigger on `sensors` with no other stream now fails at startup instead of never firing. A trigger wider than its stream, such as `sensors.>` on a `sensors.*` stream, still starts but logs a warning.
- **KV lookups give the same answer with the local cache on or off.** With it off, plain-text values were not found and large integers lost precision. With it on, text that starts like a number or boolean was cut short: `10.0.0.1` read as `10.0`, `2024-01-01` as `2024`, `0012` as `0`. Plain-text message payloads (`{@value}`) were cut the same way. All now arrive whole.
- **Editing a KV rule's trigger subject stops the old subscription.** It used to keep running, acknowledging and discarding messages; only deleting the key stopped it. The durable consumer stays on the stream, as it does after a delete, so remove it with `nats consumer rm` if you no longer need it.
- **KV rules present at startup are subscribed once.** Each JetStream subscription was started twice, which doubled its workers and left a second reader that could not be stopped: after the rule was deleted or moved it took and discarded messages. If you sized `workerCount` by measuring a KV-rule deployment, measure it again.
- **Webhook bodies over 10 MB are rejected with a `413`.** They used to be cut at 10 MB and processed, with a `200` to the sender.
- **`rules_active` counts every loaded rule.** It read `0` after startup with KV rules, and the scheduler overwrote it with its own count. In a process that runs the scheduler it now includes router and gateway rules, so check any alert that compares it to a fixed number.

## [0.26.0] - 2026-12-19

### Improvements
- **`code`, the instance's Thing code on Stone-Age.io** (optional; `RR_CODE` too). Service discovery carries it as metadata `code`, the key the platform's console joins a running service to its Thing on, as the platform's own services do. A code that is not letters, digits, dashes and underscores fails at load. The three example configs show it, commented out.
- **The face reader examples no longer forward the person's name.** The form-encoded webhook in `rules/http/webhooks.yaml` and the `http-form-webhook` template publish `userId` and drop `userName`, although the reader still sends it. A person goes on the bus by id, and the application that owns the person supplies the name to whoever reads the event (ADR 0010 rule 7 in platform-docs).

## [0.25.1] - 2026-11-30

### Fixes
- **`maxAckPending` defaults to 4 × (`fetchBatchSize` + `workerCount`)**, 1,280 at the defaults, instead of 320. The limit belongs to the consumer and every instance on the same durable shares it, so at 320 a second instance only split the first one's slots and added almost no throughput. A consumer with a backlog also sat at its limit all the time, which hid real stalls from monitoring. The default now leaves room for four instances. For more, set it to instances × (`fetchBatchSize` + `workerCount`).
- **Shutdown and rule reload return buffered messages** instead of discarding them. Pre-fetched messages count against `maxAckPending` from the moment the server sends them, so a restart used to hold up to a full fetch buffer of slots until `ackWaitTimeout` (30s) expired. In a test, a 50,000-message backlog now clears 4.4s after a restart instead of 29.9s.
- **Failed messages are redelivered after 5 seconds** instead of immediately, so a downstream that is briefly unavailable no longer uses up every `maxDeliver` attempt within milliseconds. Keep the output stream's duplicate window longer than (`ackWaitTimeout` + 5s) × `maxDeliver`.

## [0.25.0] - 2026-11-19

### Improvements
- **`workerCount` is now the one setting for consumer throughput** — `fetchBatchSize` and `maxAckPending` follow it unless set: 4× and 5× `workerCount`. Before, raising workers on its own did little, because the fixed 256-message fetch buffer brings only about 128 messages per round trip. With NATS 100 ms away, 1000 workers gave 1,200 msg/s; with this change they give 9,300 msg/s, and the new maximum of 2,500 workers gives 18,400 msg/s. The worker limit rises from 1,000 to 2,500 (it also applies to `http.server.inboundWorkerCount`). Defaults at 64 workers are unchanged in effect (fetch buffer 256), and local throughput measured the same. `maxAckPending` defaults to 320 instead of 1000, which is everything the consumer can buffer plus one message per worker, so the higher value never came into play. Values you set explicitly are kept. If your config was copied from an earlier shipped file, it still sets `fetchBatchSize: 256` and `maxAckPending: 1000`; remove those lines to get the new behavior. All three keys can now be set by `RR_NATS_CONSUMERS_*` variables without appearing in the file. See [Running far from NATS](docs/11-configuration.md#running-far-from-nats).

### Features
- **Multi-architecture container images** — each release now publishes `ghcr.io/skeeeon/rule-router` and `ghcr.io/skeeeon/nats-auth-manager` for `linux/amd64` and `linux/arm64`, tagged `X.Y.Z`, `X.Y` and `latest`. The ARM64 image runs on edge hardware whose container runtime is ARM64-only, such as cellular routers. The Dockerfile now cross-compiles for the target platform rather than building only for the machine it runs on, and CI builds both architectures on every PR.

### Fixes
- **A schedule's `timezone` failed in the container image** — `rule-router` and `rule-cli` relied on the host's timezone database, which the Alpine image and Windows don't have. A rule with `timezone: America/Chicago` therefore failed to load in Docker. Both binaries now embed the database (about 450 KB).
- **Container images reported version `dev`** — the Dockerfile didn't stamp the version, so service discovery showed `0.0.0-dev` for containers. It now takes a `VERSION` build argument, which the release sets. The image also builds with the latest stable Go and the latest Alpine 3.x, matching the release binaries, rather than a pinned older toolchain.
- **Redelivery and publish retries stored duplicate messages** — a JetStream-triggered rule's NATS action was published again whenever its trigger message was redelivered (a NAK from another action failing, or a crash before the ack), and again when a publish retry followed a lost ack. Each repeat was stored in the output stream. The router now sets `Nats-Msg-Id` on these publishes: the source message's stream and sequence, plus a hash of the rule's definition and, for `forEach`, the element index. The output stream drops a repeat within its duplicate window (2 minutes by default). The key comes from the rule's content, not its position, so adding, reordering or reloading rules, or restarting the router, can never give one rule another's ID and drop its real output. Editing a rule changes its key, which at worst lets one duplicate through. A rule that sets its own `Nats-Msg-Id` header keeps it. Core-mode, HTTP and scheduled triggers are unchanged; HTTP actions still repeat on redelivery.

## [0.24.0] - 2026-11-19

### Improvements
- **Higher default concurrency** — the old defaults left most of the router's throughput unused. On an 8-core test VM, the router goes from about 2,070 to 4,750 msg/s, with p99 latency at 2,000 msg/s down from 22 ms to 7.7 ms. The gateway's inbound ceiling goes from about 1,870 to 3,820 msg/s; above it, callers get `503`s rather than slower responses.

  | Setting | Was (code / shipped YAML) | Now |
  |---|---|---|
  | `nats.consumers.workerCount` | 2 / 4 | 64 |
  | `nats.consumers.fetchBatchSize` | 1 / 10 | 256 |
  | `http.server.inboundWorkerCount` | 10 | 64 |
  | `http.client.maxIdleConnsPerHost` | 10 | 64 |
  | `http.client.maxIdleConns` | 100 | 256 |

  The code defaults apply only to keys missing from your config. If your config was copied from an earlier shipped file, it still sets the old values, so update them to pick this up. `workerCount` and `fetchBatchSize` apply **per subscribed subject**: with 30 subjects, an instance now runs 1,920 workers and can buffer about 7,700 messages. With slow outbound HTTP endpoints, keep `fetchBatchSize` near 2–4× `workerCount`, because buffered messages' `ackWaitTimeout` clocks are already running. Keep `maxAckPending` at or above `fetchBatchSize`; the default of 1000 is unchanged.

### Features
- **Benchmark harness** — `bench/run.sh` runs the real binary against a throwaway NATS server and reports throughput and p50/p90/p99/max end-to-end latency. It loads the router by default and the gateway's inbound path with `MODE=http`. Any config key can be changed for a run with an `RR_*` variable, for example `RR_NATS_CONSUMERS_WORKERCOUNT=128 bench/run.sh -n 100000 -rate 5000`. `NATS_URL` points it at an existing server.
- **Opt-in pprof** — `metrics.pprof: true` (or `RR_METRICS_PPROF=true`) serves Go's profiler under `/debug/pprof/` on the metrics port. It is off by default; never enable it on a port reachable from outside. `PROFILE=cpu.pprof bench/run.sh` saves a CPU profile taken under load.

### Fixes
- **Example rules rendered invalid JSON** — templates insert raw text, so string fields must be quoted (`"id": "{device.id}"`), but many examples left them bare. Some also had `#` comments inside `payload: |` blocks, which become part of the payload. Every example now renders valid JSON. The night-motion example in `time-based.yaml` could never fire (`hour >= 22` and `hour < 6`); it now matches either.

## [0.23.2] - 2026-11-18

### Improvements
- **JetStream action publishes are synchronous** — a `jetstream`-mode action used `PublishMsgAsync` and then blocked on its ack, which is a synchronous publish with extra machinery. It now calls `PublishMsg` with `ackTimeout` as the deadline. Retries, error messages and `ackTimeout` behave as before. With no async pending set, the 2048-publish cap and the expiry that 0.17.0 added to stop it from stalling are gone. A failed ack now increments `action_publish_failures_total` once, not twice.

## [0.23.1] - 2026-11-14

### Security
- **Built with a Go toolchain that fixes GO-2026-6859** — the 0.23.0 binaries were built with Go 1.27.3, whose HTTP/1 server can crash on a race between `MaxBytesReader` and request headers. `govulncheck` reports the affected `net/http` code as reachable from all three binaries, and `rule-router` runs `net/http` servers for the gateway and for metrics. Releases are now built in GitHub Actions on the latest stable Go, so they carry current standard-library fixes. No code changed for this; upgrade to pick up the rebuilt binaries.

### Improvements
- **Dependency updates** — `nats.go` 1.55.0, `nkeys` 0.4.17, `gocron` 2.23.1, `prometheus/client_golang` 1.25.0, `oauth2` 0.37.0, `pflag` 1.1.0, and `goccy/go-json` 0.12.0, which now matches `encoding/json`'s decoding and error reporting more closely: invalid JSON anywhere in a payload is a syntax error, and error messages read as `encoding/json`'s do. The web rule builder's dependencies are updated too (Vue 3.5.45, Vite 8.3.8, `cron-parser`, `cronstrue`, `yaml`), clearing four high-severity `npm audit` findings.
- **CI** — every push and pull request now runs `gofmt`, `go vet`, the WASM build, `go test -race`, `govulncheck`, and the web build. Pushing a version tag builds and publishes the release, using this file's section for the release notes.

## [0.23.0] - 2026-11-07

### Features
- **`nats-auth-manager` registers on NATS service discovery** — each instance registers as micro service `nats-auth-manager`, so `nats micro ls` lists it alongside `rule-router`, and a ping to `rule-router` still finds routers only. Identity only, with no endpoints: version, start time, and `host`, `bucket`, and `kvKeys` metadata (the keys the instance keeps fresh). It shows at a glance whether the manager is running — otherwise a stopped manager shows up only as `401`s once tokens expire — and catches two instances on one bucket, which both refresh every token and, with a provider that revokes the previous token on issue, invalidate each other's tokens. Never fatal: a credential without subscribe permission on `$SRV.>` runs normally and is simply not listed. The auth manager now logs asynchronous NATS errors (such as those permission refusals) as `NATS asynchronous error` lines; before, it discarded them.
- **Optional rule `name`** — a rule may carry a `name:` label. It changes no behavior, but load errors now identify the rule as `rule 0 ("Alert on high temp") in f.yaml`, `rule-cli` prints it, `rule-cli new` asks for it, and every template sets one.
- **Web rule builder: clearer, touch-friendly sidebar** — rows show the rule name, then its trigger and action on separate lines, and search matches names. Controls are sized for touch on coarse-pointer devices (tablets in landscape included), and tapping a file header collapses it, with rename as its own button.
- **Web rule builder: confirm before destructive edits** — removing a rule, removing a condition group, or clearing conditions now asks first, since edits auto-save and cannot be undone. The prompt says how many conditions will be lost, and an empty group is removed without asking.

## [0.22.0] - 2026-11-05

### Fixes
- **One failing action stopped every action after it, and a 4xx was retried as if it could succeed** — a JetStream-triggered message ran its matched actions in order and stopped at the first failure, then NAK'd the message. So a rule whose HTTP endpoint returned `404` silently starved every rule after it on the same subject, while the actions before it fired again on each redelivery (three copies at the default `maxDeliver`). Every action now runs whether or not another fails. A 4xx other than `408`/`429` is now permanent: it is not retried, even with `retry.maxAttempts` set, and a message whose failed actions all failed that way is terminated rather than redelivered. A 5xx, `408`, `429`, transport error, or NATS publish failure still NAKs the message, and redelivery still re-runs the actions that succeeded — to keep a retryable HTTP call from repeating a publish, put the call on its own subject or set a `Nats-Msg-Id` header. The `failed to process message` log line gains a `redeliver` field.

## [0.21.0] - 2026-10-15

### Features
- **NATS service discovery** — each `rule-router` process registers as micro service `rule-router`, so `nats micro ls` (or any `$SRV.PING` / `$SRV.INFO` / `$SRV.STATS` client) shows what is running, which version, and where. Identity only, with no endpoints: name, version, start time, and `host` and `features` metadata. Never fatal — a credential without subscribe permission on `$SRV.>` runs normally and is simply not listed, though the server's refusals are logged and counted in `nats_async_errors_total{kind="permissions_violation"}`. `nats-auth-manager` does not register.

### Fixes
- **`metrics.enabled: true` on its own failed startup** — the `:2112` / `/metrics` / `15s` defaults were applied before the config was read, when metrics were always still disabled, so they never applied: enabling metrics (in the file or with `RR_METRICS_ENABLED=true`) without also setting `address`, `path`, and `updateInterval` failed with `invalid metrics update interval`. They now apply after loading, whenever metrics are enabled. The shipped config files set all three and were not affected.
- **`nats_connection_status` read `0` on a connected instance** — the gauge was only set by the disconnect, reconnect, and closed handlers, so it read `0` from startup until the first reconnect, and an alert on `nats_connection_status == 0` fired on healthy instances. It is now set to `1` when the initial connect succeeds.
- **Removing a schedule rule from the KV store could leave its cron job firing** — two causes. A put that replaced a key's schedule rules with other rules skipped the cron rebuild whenever no schedule rules remained, so removing the last one left its job running. And the jobs registered at startup lacked the tag a rebuild removes by, so a rule already in the bucket when the process started was never stopped by a KV delete, and ran twice after the first rebuild. Cron jobs are now rebuilt whenever the written key had or has schedule rules (and no longer when it has neither), and startup jobs carry the tag.
- **A KV rule update could hand one rule's throttle window to another** — leading-mode throttle state is keyed by a rule number, and every KV update renumbered all KV rules, in map iteration order, so even an unrelated change could reshuffle them. An open window could then suppress a different rule while the throttled rule fired again inside its own window. Each KV rule is now numbered once and keeps its number while it is loaded: writing a key starts that key's rules with fresh throttle state, and rules under other keys keep theirs. A SIGHUP reload still clears all of it.
- **The `forEach` limit error named a config key that does not exist** — it said `maxForEachIterations`; the key is `forEach.maxIterations`.
- **`rule-cli kv push --help` promised dotted keys** — `sensors/tank.yaml` is stored as `tank`, not `sensors.tank`, as the documentation already says. The help text now agrees; keys are unchanged.
- **`docker compose` could not start `nats-auth-manager`** — the service set `RR_NATS_URLS`, which the auth manager ignores (its prefix is `AUTH_MGR_`), so it dialed `localhost`; `config/auth-manager.yaml` required a `/etc/nats/rule-router.creds` that nothing mounts; and the variables its example providers reference never reached the container. The service now sets `AUTH_MGR_NATS_URLS` and passes the provider variables through from `.env`, and the example config, like the other shipped configs, sets no NATS auth — uncomment `credsFile` if you run the binary against it directly with a creds file. The service still needs its `tokens` bucket and your providers' settings; see the README.

### Security
- **KV rules no longer expand `${VAR}`** — a rule in the KV rule store was expanded against the router's whole environment, so anyone with write access to the rule bucket could read any variable in it (credentials, tokens) by copying `${...}` into a payload. `${VAR}` is now expanded only in file rules. A KV rule that uses `${...}` in any field file rules would expand is rejected with an error naming the variable and field, rather than left as literal text — an `hmac.secret` of `"${X}"` would otherwise have become the secret itself. `rule-cli kv push` runs the same check before uploading. For a secret in a KV rule, store it in a KV bucket and use `{@kv.bucket.key}` (works in `hmac.secret` and in templated action fields: URL, method, payload, headers). `{@kv...}` values are still readable by anyone who can write rules — that is intended; keep only secrets meant for rules in the buckets rules can reference. **Breaking:** after upgrading, a KV rule using `${...}` fails to load (`failed to parse rules from KV`) and does not run. A rule edited to add `${...}` while the router is running is rejected and its previous version keeps running from memory until the next restart, when it is rejected too. Before upgrading, search the rule bucket for `${` and move those values into KV.

## [0.20.0] - 2026-10-04

### Features
- **`not_exists` condition operator** — true when a field is missing or `null`, the exact inverse of `exists`. It is the only way to act on a field's *absence*: every other operator (including `neq`, `not_in`, `not_contains`) is `false` on a missing field, and condition groups have no `not`. Sources often signal state by omission — OwnTracks drops `inregions` outside every region — and without this a rule copying that state into KV either rendered invalid JSON (`"inregions": ,`) or, gated on `exists`, never fired on exit and left the last value standing. Works on message paths, headers, query parameters, and KV lookups. Available in `rule-cli new`, the web rule builder, and the help text.
- **New example: `rules/router/owntracks.yaml`** — OwnTracks location messages into a per-person KV entry (`$KV.owntracks.<user>`: lat/lon, accuracy, SSID, regions), as an `exists` / `not_exists` pair so exactly one write lands per message.
- **Verify Stripe, Slack, and Standard Webhooks signatures** — an `hmac` block takes `scheme: stripe | slack | standardwebhooks` plus a `secret`, covering providers that sign a timestamp with the body (Svix, Clerk, Resend, OpenAI, …) and could previously only be verified downstream. Presets are hardcoded per vendor rather than a configurable template; setting `header`/`algorithm`/`encoding`/`prefix` alongside a scheme is a load error. The timestamp tolerance is a fixed five minutes. `webhook_hmac_verifications_total` gains an `expired` result for a valid signature with a stale timestamp, so clock drift is distinguishable from a wrong secret. A block without `scheme` behaves as before.
- **Random value functions** — `{@random.int(min,max)}`, `{@random.float(min,max,decimals)}`, and `{@random.choice(a,b,…)}` for synthetic and fixture data. Not for nonces or IDs (`uuid4()`/`uuid7()` remain the answer). Calls are validated at load against the parsed rule, so a malformed call fails the load instead of rendering an empty hole mid-payload, while a comment *documenting* the syntax is ignored. `,` is now allowed inside a template token, so `{foo,bar}` renders empty rather than literally.
- **6-field cron expressions** — schedules accept an optional leading seconds field for sub-minute intervals; 5-field expressions are unchanged. The loader and scheduler now share one parser (`rule.CronParser`), so they can no longer disagree about a rule. Dropped fires (a fire arriving while the previous run is still going) are now counted in `scheduler_job_runs_total{status="singleton_rescheduled"}` with run time in `scheduler_job_duration_seconds`, and each job logs its resolved cadence at registration.

### Fixes
- **`rule-cli check -n` and `_rule_N/` test groups evaluated the whole file** — the rule index only chose which trigger to mock; every rule in the file was loaded into the processor. When rules shared a trigger subject, a check reported a sibling's match as the selected rule's, and a `not_match` test failed because a *different* rule fired. Both paths now load only the selected rule, as the browser tester already did.
- **`exists` logged a warning on every message missing the field** — a missing field was handled as a resolve failure and logged at `warn` before evaluating to `false`. Absence is the answer an existence check asks for, so `exists` and `not_exists` no longer log it.
- **Pattern 11 in the patterns guide never matched** — its trigger subject was `events.location.{user_id}`; templates are not expanded in trigger subjects, so it subscribed to that literal token. It now uses `events.location.*` and `{@subject.2}`.

### Improvements
- **A template in a trigger subject or path is now a load error** — `trigger.nats.subject: "events.location.{user_id}"` used to load and pass `rule-cli lint`, then subscribe to the literal token `{user_id}` and never fire, with nothing at runtime saying why (the Pattern 11 bug above). Any `{` or `}` in `trigger.nats.subject` or `trigger.http.path` is now rejected, and the error spells out the rewrite: `"events.location.*" with {@subject.2}` (or `{@path.N}` for an HTTP path). The check sits in the loader, so file and KV loading, `rule-cli`, and the browser tester all enforce it, and the web rule builder flags it as you type. **Breaking:** a rule with a brace in its trigger no longer loads — it never matched anything, so nothing working stops working.
- **`rule-cli test` names failures by rule** — results in a multi-rule suite read `_rule_1/not_match_1.json` instead of a bare `not_match_1.json` repeated once per group.
- **`rule-cli check`, `test`, and `lint` no longer print usage after a runtime failure** — failing tests or a non-matching check were followed by the full flag reference, burying the result. Usage still prints for flag errors.
- **`rule-cli scaffold` recognizes existence checks** and suggests a test with the field removed. Scaffold tips and generated READMEs drop the stale "New v0.4 syntax" wording.
- **Documentation** — an `exists` / `not_exists` reference with a missing / null / present table, an optional-fields section in the KV-write pattern, and troubleshooting entries for negative operators on missing fields and for unquotable optional arrays.

### Security
- Bumped the transitive `nanoid` dev/build dependency to 3.3.19 to clear GHSA-2v37-7h3g-55p8 / CVE-2026-67213 (infinite loop when `customAlphabet` or `customRandom` is called with size 0). Build-time only — it reaches the web rule-builder through vite → postcss, which never calls the custom generators, so the bug was not reachable; bumped to clear the Dependabot alert.

## [0.19.0] - 2026-08-25

### Features
- **Form-encoded request bodies decode into fields** — a request sent with `Content-Type: application/x-www-form-urlencoded` is now parsed into normal message fields, so `{device_id}` works exactly as it does for JSON. Previously the body failed JSON parsing and fell through to the raw-string path, arriving as `{"@value": "device_id=9876&user_id=42"}` with no way to address a field. This is what HTML form posts and many embedded and industrial devices send. Decoding lives in `NewEvaluationContext`, the single payload→fields boundary, so the gateway, `rule-cli check`, and the browser tester all pick it up.
  - Values stay strings. Types are never inferred, because inference corrupts data — a PIN of `007` would become `7`. Nothing downstream needs it: `Evaluator.toFloat` parses strings for the numeric operators and `compareValues` stringifies the other side for `eq`, so a condition written against a form field behaves identically to one against JSON.
  - A key repeated in the body becomes an array, reachable through the traverser and `forEach`.
  - A malformed body is an **error**, not the partial parse `url.ParseQuery` returns. This diverges from the lenient JSON path deliberately: a silently dropped field reads as absent and can flip a condition rather than raise one.
  - Decoding is opt-in by the sender — a form body sent without the header still takes the JSON path. Header canonicalization now runs *before* the payload decode, so a caller spelling it `content-type` selects the same decoder.
  - **The bar for a third decoder is deliberately high**, and is written down above `contentTypeForm`: no configuration, and the existing `map[string]any` shape. XML (element/attribute/namespace ambiguity), multipart (files are not fields), CSV (header and delimiter policy), and Protobuf/Avro (schema registry) all fail it.
- **Query parameters via `{@query.name}`** — HTTP rules can read the request URL's query string. Names are matched verbatim (HTTP defines query names as case-sensitive, unlike headers), values are strings that coerce in conditions like header values do, and a repeated name keeps only its first value.
  - Query values are **never merged into the message object**. Query data is attacker-supplied in a way an HMAC-gated body is not, so letting `?user_id=1` shadow a body field would be a privilege-escalation path; a rule that wants a query value has to name it.
  - The query never affects rule matching or the Prometheus `path` label — both key off `r.URL.Path` alone.
  - `HTTPRequestContext` gained a `Query` field of the new named type `rule.QueryParams`, so it cannot be transposed with the headers argument at a `ProcessHTTP` call site. **Breaking for embedders:** `Processor.ProcessHTTP` and `NewHTTPRequestContext` each take one additional argument.

### Improvements
- **`rule-cli check` gained `--header` and `--query`** — it previously hardcoded empty headers, so there was no way to exercise a header-driven condition, and no way to reach the form decoder at all. `--header 'Name: value'` is repeatable; `--query` takes a raw query string and tolerates a leading `?` so it can be pasted from a URL. The command also gained a worked `Example:` block covering both, plus KV mocks and multi-rule selection.
- **New `http-form-webhook` rule template** (`rule-cli new --template=http-form-webhook`) covering a form body and a query parameter together, with the payload-quoting rule for optional fields called out.
- **Scaffolded HTTP tests seed `Content-Type`** in `_test_config.json` so the body decoder is discoverable in the file being edited, and scaffold tips now mention `headers`, `query`, and that a message file may hold a form body or plain text rather than JSON.
- **Documentation** — new *Request body formats* section in the gateway guide, a *Query parameters* section in the system-variables reference, two troubleshooting entries (empty form fields, empty query parameters), two examples in `rules/http/webhooks.yaml`, and `{@query.name}` added to the web rule-builder's autocomplete and help modal. The browser tester gained a **Query Params** field on HTTP triggers.

### Fixes
- **Stale documentation links** — six links in `cmd/rule-cli/README.md` and `cmd/rule-router/README.md` pointed at pre-renumbering doc filenames (`docs/02-system-variables.md`, `docs/05-security.md`, and so on) that have not existed for some time. The `rule-cli` template list in the README was also missing `nats-core-mode`, and the troubleshooting guide's `rule-cli check` example used a stdin-and-positional-argument form the command has never accepted.

## [0.18.0] - 2026-08-12

### Fixes
- **A failed local KV cache reported itself as initialized** — `InitializeKVCache` logged `failed to subscribe to KV changes` and then returned `nil`, and `subscribeToKVChanges` beneath it returned `nil` whether one bucket failed or all of them did, making the error check above it dead code. The caller's fail-soft branch — `continuing with direct NATS KV access` — was therefore unreachable, and startup logged `local KV cache initialized successfully` even when not a single watcher had been established. Nothing was ever wrong with the *results* (`KVContext` reads straight from NATS KV whenever the cache misses, so `{@kv.bucket.key}` stayed correct), but the process ran without the cache while claiming otherwise, and the reconnect handler only cycles watchers that already exist, so the state was permanent. A total watch failure is now returned as an error naming the buckets, and the cache is switched off rather than left enabled and permanently empty. A *partial* failure is still non-fatal — the buckets that did attach keep their speedup, the rest read through — but the warning now says the fallback lasts for the life of the process. Duplicate "initializing"/"initialized successfully" log lines between the broker and its caller are gone.
- **A malformed `mockTime` produced confidently wrong results in both testers** — the browser rule tester and `rule-cli check` both parsed the mock timestamp as `if t, err := time.Parse(...); err == nil`, so anything that was not RFC3339 was discarded and the rule was evaluated against the *real* clock — with the outcome reported as a normal, successful result. A rule gated on `{@time.hour}` or `{@day.name}` would simply appear not to match, for a reason the author had no way to see. Both paths now report the parse failure instead. The web UI validates the field client-side already, so this is a backstop there; for `rule-cli` it was reachable directly.
- **A rule with an invalid HTTP wildcard path was dropped rather than rejected** — `Processor.LoadRules` logged `failed to compile HTTP path pattern, skipping rule` and carried on, then returned `nil`. Rules loaded from disk or KV cannot reach this (the loader runs `ValidatePathPattern` first), but rules built programmatically — `rule-cli`, the browser tester, tests — could, and a route that silently does not exist is among the harder absences to debug. `LoadRules` now fails and names the offending path. Note that a failed load leaves the Processor partially indexed and it must be discarded; every caller already builds a fresh one, and rule reloads go through a new app (SIGHUP) or `ReplaceKVRuleSet` (KV).

### Improvements
- **`gofmt` no longer reports every file in the repository** — with `core.autocrlf=true` and no `.gitattributes`, a Windows checkout produced CRLF Go files, so `gofmt -l .` listed all 97 of them and any presubmit built on it was useless. Added `.gitattributes` pinning `eol=lf` and renormalized the tree. File contents were already correctly formatted; only line endings changed.
- **Package documentation for every package** — 11 of 15 packages had no doc comment at all, and three (`internal/cli`, `cmd/rule-cli/cmd`, `cmd/rule-cli/templates`) rendered the string `file: internal/cli/builder.go` as their package documentation, because a `// file: <path>` header sat directly above the `package` clause and godoc adopted it. Every package now has a real doc comment, including `Command …` docs on all four binaries. The 88 `// file:` headers are gone; they were redundant with the path and went stale on rename.
- **Go style pass across the tree**, following [Effective Go](https://go.dev/doc/effective_go) and the [Google Go Style Guide](https://google.github.io/styleguide/go/). No behavior changes beyond the two fixes above, but the API surface moved in several places. **Breaking for anything embedding these packages**, though nothing outside this repo does yet:
  - `Get` prefixes dropped from 43 accessors — `broker.GetNATSConn()` → `Conn()`, `Processor.GetSubjects()` → `Subjects()`, `SubjectContext.GetToken()` → `Token()`, and so on.
  - Package-name stutter removed: `metrics.MetricsCollector` → `metrics.Collector`, `logger.NewLogger` → `logger.New`, `rule.RulesLoader` → `rule.Loader`, `rule.RuleIndex` → `rule.Index`, `httpclient.HTTPExecutor` → `httpclient.Executor`, `gateway.ServerConfig` → `gateway.Config`, and `tester.TestConfig`/`TestResult`/`TestSummary`/`TestGroup`/`TestJob` → `Config`/`Result`/`Summary`/`Group`/`Job`. `BaseApp.RulesLoader` is now `BaseApp.Loader`; `ElementError.Error` is now `.Err`.
  - `rule.NewProcessor` takes functional options — `NewProcessor(log, WithMetrics(m), WithKVContext(kv), WithSignatureVerification(sv), WithMaxForEachIterations(n), WithTimeProvider(tp))` — replacing four positional parameters that were usually `nil, nil, nil`. `SetMaxForEachIterations` and `SetTimeProvider` are gone: a Processor is shared across worker goroutines the moment it serves, so its configuration belongs at construction. An options struct would not work here, since `MaxForEachIterations: 0` legitimately means "unlimited" and could not be told apart from "unset".
  - `SubscriptionManager.Stop()` and `deferred.Coalescer.Submit()` no longer return values no caller could act on. Every execution site shuts its producers down before stopping its coalescer, so a post-`Stop` submit means a message raced shutdown — by which point it has already been acked, answered, or delivered at-most-once. The drop is logged and counted by `throttle_deferred_total{outcome="dropped"}` as before.
  - `interface{}` → `any` throughout (133 occurrences); `fmt.Errorf` with no format verb → `errors.New` (83); `BaseApp.Close` returns `errors.Join(errs...)` rather than formatting `[]error` through `%v`, so shutdown failures stay inspectable with `errors.Is`/`errors.As`.
  - **Log/error message text changed:** interpolated values are now quoted with `%q` rather than hand-written `'%s'`, so `failed to get stream 'ORDERS'` reads `failed to get stream "ORDERS"`. Update anything grepping log output for the old form.

## [0.17.0] - 2026-08-10

### Fixes
- **`action.nats.mode` was ignored — every action published over JetStream** — the Processor built the evaluated `NATSAction` without copying `Mode`, and every publisher (`NATSBroker.Publish`, the shared `actionPublisher`, the gateway) resolves the transport from the *evaluated* action. `mode: core` therefore fell back to the global `nats.publish.mode` on all three features since 0.15.0. The practical damage lands on subjects deliberately marked core because no stream covers them (device heartbeats and similar): each publish waits out `ackTimeout` for an ack that can never arrive, then fails. The web tester's mode field, read from the same evaluated action, was likewise always blank. Both the plain and `forEach` action paths now carry `Mode`, pinned by `TestActionMode_SurvivesEvaluation`.
- **Unacked JetStream publishes leaked pending slots until the publisher stalled permanently** — the client was configured with `WithPublishAsyncMaxPending(2048)` but no async publish timeout, so a publish whose ack never returns held its pending slot for the life of the process. Publishing steadily to a subject no stream captures (see above) filled the pending set within hours, after which *every* JetStream publish — including correctly configured ones — failed with `stalled with too many outstanding async published messages`, with no recovery short of a restart. Pending publishes now expire at `ackTimeout + 5s`, so an unstreamed subject costs one error per fire instead of degrading the whole process. `ackTimeout` remains the deadline callers see.
- **Shutdown closed shared resources while the application was still unwinding** — the lifecycle manager cancelled the run context and went straight into `Close()` without waiting for `Run()` to return. `Run` is where each feature stops in order (gocron draining in-flight jobs, HTTP servers finishing requests), while `Close()` tears down the NATS connection those stops publish through — so a scheduler with jobs in flight drained its connection out from under them and could take the full publish timeout per stuck job to unwind. Shutdown now waits for `Run` to return, bounded at 30s, before closing anything.
- **`nats: invalid subscription` errors on every KV bucket at shutdown** — KV watcher subscriptions are created with the broker context, and nats.go unsubscribes them itself the moment that context is cancelled. `Close()` cancels first and then calls `Stop()`, so it lost that race on every bucket and reported four failures on an otherwise clean shutdown. An already-torn-down subscription is now treated as success.
- **A panic in a core-mode rule took down the process** — `Responder`'s NATS message handler had no `recover()`, and nats.go invokes subscription callbacks without one of its own, so a panic while evaluating a `mode: core` or `reply: true` rule crashed the binary. The equivalent panic on a JetStream rule, an inbound webhook, or a cron job was already contained at each of those sites. Core delivery is at-most-once with nothing to redeliver into, so the handler now logs the panic with its stack, counts it, and drops the message.
- Removed a duplicate `SubscriptionManager.Stop()` on shutdown — `BaseApp.Close` stopped it and then `Broker.Close` stopped it again, re-logging "stopping all subscriptions" and re-waiting on already-finished workers. `Broker.Close` owns the NATS teardown order and keeps the call.

### Improvements
- **NATS async errors are no longer discarded** — the connection had no `nats.ErrorHandler`, which is the only place two failures are ever announced: a **slow consumer** (a subscription fell behind, so nats.go dropped messages from its pending buffer) and a **permissions violation** (the account may not publish or subscribe on a subject). Both were silent, and the second is particularly costly to debug: a denied publish never gets an ack, so it looks exactly like a subject with no stream — nothing until something times out. Both are now logged with the subject and counted by the new `nats_async_errors_total{kind}` metric (`slow_consumer` / `permissions_violation` / `other`); any non-zero value is worth investigating.
- **Core-delivered messages have an action deadline** — the responder ran a message's actions on `context.Background()`, so a rule could hold its subject for as long as its retries multiplied out (3 × `ackTimeout` for a publish, or the HTTP client timeout per attempt). Since NATS delivers a core subscription's messages one at a time, that is also how long the subject stops being read — long enough to overflow the pending buffer and silently drop messages. Actions are now capped at 30s per message, matching the bound the JetStream path already gets from its consumer's ack wait, so a wedged action costs one slow message instead of the subscription. The serial-dispatch constraint itself is now documented: keep core rules cheap, put slow outbound work on a JetStream trigger, and scale core subjects with `queue` rather than expecting in-process concurrency.
- **One publish path for every feature** — publishing a NATS action was implemented three times: `ActionPublisher.PublishWithRetry` (router and core responder), `NATSBroker.Publish` (scheduler, and HTTP `publishResponse`), and the inbound gateway's own `publishToNATS`. Only the first honored `nats.publish.maxRetries`, so the scheduler — unattended, on a cron, the feature most exposed to a transient blip — and every inbound webhook silently had retries disabled, and each copy was another place to forget a field when the action shape changes (which is how `action.nats.mode` came to be dropped). The broker now owns a single `ActionPublisher` and the other two paths delegate to it, so mode resolution, ack wait, and retry policy are identical everywhere and configured in one place. The gateway takes it as a one-method `NATSPublisher` interface and no longer holds a JetStream handle or its own copy of the publish config. **Behavior change:** inbound webhook and scheduler publishes now retry per `maxRetries`/`retryBaseDelay` as documented; inbound shutdown remains bounded by the shutdown grace period.
- **Startup warning for rules that publish to unstreamed subjects** — trigger subjects have always been validated against the discovered streams (strictly: a consumer cannot exist without a stream), but action subjects were never checked, so a JetStream publish to a subject no stream captures surfaced only as a recurring `timeout waiting for publish ack`, once per fire, with nothing pointing at the cause. Every rule's static NATS action subject — router, gateway, and scheduler alike, plus an HTTP action's `publishResponse` — is now checked once at startup and, for KV-loaded rules, as each key arrives; offenders are named in a single warning. Almost always the action meant `mode: core`. The consequences differ by feature, which is why it is worth catching early: on a cron it fails silently every fire; in the gateway the webhook already returned `200 {"accepted"}`, so the payload is lost; in the router the failed publish NAKs the trigger message, so the rule burns `maxRetries × ackTimeout` and redelivers until `MaxDeliver` dead-letters it. Deliberately a warning, not an error — a stream created after startup is legitimate and `RefreshStreams` picks it up. Skipped as unknowable or inapplicable: templated subjects (resolved only per evaluation), core-mode actions, and `request: true` actions (core request/reply). Silent when no streams are visible at all, so a credential that cannot list streams reports a permissions problem rather than condemning every rule.

## [0.16.0] - 2026-07-25

### Features
- **Trailing-edge throttle (`mode: trailing`)** — an action throttle can now emit the *last* value in its window instead of the first. `mode: leading` (the default, and the only previous behavior) fires immediately and drops the rest of the window; `mode: trailing` holds the evaluated action, replaces it each time the rule matches again, and emits whatever is pending when the window closes. Leading suits alerting (you want the page now, and one of them); trailing suits settling state — a dial being turned, a setpoint, a config being edited. Details worth knowing: the window is **fixed from the first message, not reset on each one**, so a continuously busy key emits once per window rather than starving forever; delivery becomes **at-most-once** because the trigger is ACKed when the window opens (a clean SIGTERM flushes pending batches, a crash loses them); a `forEach` fan-out is held and replaced as **one batch**, so the "last value" is the last batch, never a single element of it. Trailing mode is rejected at load time on triggers and alongside `request: true`, since in both cases something is waiting for a reply that a deferred action cannot provide. New metric `throttle_deferred_total{outcome}` tracks the lifecycle (`coalesced`/`emitted`/`dropped`/`error`).

  Every `Process*` method now returns a `rule.Outcome{Immediate, Deferred}` rather than a bare `[]*Action`. A deferred action is indistinguishable from an immediate one by inspection, so a single slice would let any caller loop over "the actions" and publish a held one immediately — silently, with no error. Splitting them at the point of evaluation makes that unrepresentable rather than merely documented. `Outcome.All()` flattens both for inspection (rule-cli, the web tester, assertions); executing its result is never correct. **Breaking for anything embedding the rule engine**, though nothing outside this repo does yet.
- **Liveness & readiness probes for every feature mode** — the metrics server now serves `/health` (liveness — always `200` once the process is up) and `/ready` (readiness — `200` only once startup has finished (broker connected, initial KV rule sync done) and the NATS connection is currently live; `503` before that and on any subsequent disconnect). Previously the only HTTP health endpoint lived on the gateway inbound server, so router-only and scheduler-only deployments had no probe target. The endpoints require `metrics.enabled` (set in the shipped config files; the built-in default is `false`); the gateway's existing `/health` is retained for backward compatibility. Wire them to Kubernetes `livenessProbe`/`readinessProbe`.

### Improvements
- **`debounce` renamed to `throttle`** — the block is now spelled `throttle` on both triggers and actions. The old `debounce` spelling still loads and behaves identically but logs a deprecation warning at startup; setting both on the same trigger or action is a load-time error. The rename matches what the code always did internally (`ThrottleManager`, `throttle_suppressed_total`) and what the default mode actually is — a leading-edge rate limit, not a debounce. Now that `mode: trailing` provides real debounce semantics, keeping the old name would have been actively misleading. The web rule-builder, `rule-cli` templates, and all docs use the new spelling; the builder still *reads* `debounce` when importing existing YAML.
- **Honest trigger-throttle documentation** — a trigger throttle skips evaluation entirely, so it samples the input stream and can discard the very message that would have matched: with a 5s window and a `temperature > 30` condition, a reading of 20 at t=0 consumes the window and a reading of 50 at t=1 is never evaluated, so no alert fires. The docs previously presented trigger and action throttles as interchangeable and showed a combined example that walked straight into this. They now state the trade-off plainly and scope trigger throttles to unconditional or evaluation-expensive rules. The `nats-debounce` scaffold (which demonstrated exactly the broken pattern) is replaced by `nats-throttle` and `nats-throttle-trailing`.
- **`forEach` + action-throttle semantics pinned** — an action throttle gates the action as a unit and runs *before* `forEach` expansion, so a whole fan-out passes or is suppressed together and the key resolves against the trigger context. `key: "{sku}"` on a `forEach` action therefore does **not** give one window per SKU (`sku` does not exist at the message root, so it resolves empty). This was always the behavior; it is now documented and covered by tests so it cannot drift silently.
- **Metrics/health server timeouts** — the metrics server (which also serves `/health` and `/ready`) and the `nats-auth-manager` metrics server were constructed with no timeouts, leaving those listeners able to hold connections open indefinitely (Slowloris). Both now set `ReadHeaderTimeout`, `ReadTimeout`, and `IdleTimeout`. No `WriteTimeout` is set, so a large scrape over a slow connection is never truncated mid-response. The gateway inbound server was already fully configured.
- **Dependency refresh** — `nats.go` 1.49.0 → 1.52.0, `gocron/v2` 2.19.1 → 2.22.0, `client_golang` 1.23.2 → 1.24.1, `zap` 1.27.1 → 1.28.0, `nkeys` 0.4.15 → 0.4.16, plus web build deps (`vite` 8.0.8 → 8.1.5, `vue` 3.5.31 → 3.5.40, `cronstrue` 3.14 → 3.24, and others). No advisories outstanding on either side; routine maintenance.
- Replaced three `err != http.ErrServerClosed` comparisons with `errors.Is`, per the project's error-handling convention; removed a dead `outboundSetupTimeout` constant and a redundant `streamNames` allocation in the stream resolver (both flagged by staticcheck). `gofmt`, `go vet`, and `staticcheck` are now clean across the tree.

- **Fail-safe file-mode reload** — on `SIGHUP`, the rules directory is now loaded and validated *before* the running application is torn down. If validation fails, the reload is aborted and the current rules keep serving (with the error logged) instead of the process exiting — a bad rule edit can no longer take down a running router. This mirrors the keep-last-good behavior the KV rule watcher already provides. KV-mode reloads are unchanged (already fail-safe per key).
- **Gateway drains accepted webhooks on shutdown** — inbound workers now drain the work queue until it is closed rather than exiting on context cancellation, so webhooks already acknowledged with `200 {"accepted"}` are published before shutdown completes (bounded by the shutdown grace period; publishing uses a background context so cancellation of the lifecycle context no longer aborts in-flight publishes). Previously queued-but-unstarted accepted jobs could be silently dropped.
- **Bounded initial NATS-connect retry** — if NATS is unreachable at startup, the broker now retries the initial connection (10 attempts, 2s apart) before giving up, so a NATS server that is slow to come up (e.g. started alongside rule-router under docker-compose) no longer crash-loops the process on the first failure. Reconnect behavior after a successful connect is unchanged.
- **Per-rule match metric** — `rule_matches_total` gained a `trigger` label (the NATS subject, HTTP path, or `schedule:<cron>`) so you can see which rule is matching or has stopped. **Breaking:** it is now a labelled `CounterVec` and is counted once, at rule evaluation; the previous double-count on NATS delivery paths is gone (see Fixes), so absolute values differ from 0.15.x. Update any dashboards or alerts that reference it.
- **`rule-cli check`/`test` surface rule load errors** — a rule that fails to load now reports the load error and exits non-zero, instead of silently evaluating an empty rule set and reporting "no match". Brings the CLI in line with the WASM tester and the runtime loader, which already checked this.
- **NKey signature-verification test coverage** — added table-driven unit tests for the signature path (valid, tampered payload, wrong signer, malformed signature, invalid/short key, missing headers, disabled, case-insensitive and custom header names, plus metric outcomes). The condition-operator set is now defined once in the rule package and shared by the loader and `rule-cli` validator instead of being duplicated.

### Fixes
- **Unbounded metric cardinality on wildcard HTTP routes** — `http_inbound_requests_total` and `http_request_duration_seconds` labelled `path` with the raw request path, so every distinct URL matching a wildcard rule (`/internal-api/>`, `/webhooks/*/events`) minted a new Prometheus series. High-traffic wildcard routes over per-user or UUID paths grew series count without bound. Both metrics now label `path` with the **matched rule route** — the pattern for wildcard rules, the path itself for exact rules — so cardinality is bounded by rule count. Unmatched paths continue to use the `path="_unknown_"` sentinel. **Breaking for dashboards:** queries filtering on a concrete path that was served by a wildcard rule must now filter on the pattern instead.
- `rule_matches_total` was incremented at both rule evaluation and NATS action delivery, double-counting matches on NATS-triggered rules. It is now counted exactly once, at evaluation.
- Fixed a panic in NKey signature verification when the supplied public key was shorter than 16 characters (the truncated-key log line sliced out of range).
- Guarded the bootstrap logger against a nil-pointer dereference if `zap.NewProduction()` fails, falling back to a plain stderr JSON handler.
- Corrected the troubleshooting docs, which referenced a non-existent `http_action_attempts_total` metric — the real metrics are `http_outbound_requests_total{status_code}` and `http_outbound_duration_seconds`.

## [0.15.0] - 2026-07-04

### Features
- **Selectable JetStream/core delivery mode on NATS triggers and actions** — the JetStream-vs-core choice, previously global-only for publishes (`nats.publish.mode`) and implicit for subscriptions, is now expressible per rule:
  - **`trigger.nats.mode: core`** subscribes via a plain core NATS subscription instead of a JetStream pull consumer: at-most-once, lowest latency, no stream or consumer required (the subject is excluded from stream validation). Optional `queue` load-balances across instances (now valid on any core-mode trigger, not just `reply: true`). Served by the generalized core responder, which now executes NATS/HTTP actions in addition to answering `reply: true` requests. Default remains JetStream.
  - **`action.nats.mode: jetstream | core`** overrides the global `nats.publish.mode` for a single action (router, gateway, and scheduler publish paths). Operational tuning (`ackTimeout`, `maxRetries`, `retryBaseDelay`) stays global.
  - The Processor now filters rules per transport (JetStream consumer vs core subscription), so a subject covered by both — directly or via overlapping wildcards — fires each rule exactly once on its own transport. This also stops the JetStream path from redundantly evaluating `reply: true` rules it can never answer.
  - Validation: `mode` must be `jetstream` or `core`; `reply: true` implies core and rejects `mode: jetstream`; `queue` requires a core subscription. Surfaced across `rule-cli new`, the web rule builder (trigger mode select, action publish-mode select), and the WASM tester.

### Security
- Bumped the transitive `postcss` dev/build dependency from 8.5.8 to 8.5.15 to clear CVE-2026-41305 (XSS via unescaped `</style>` in CSS stringify output). Build-time only — the web rule-builder does not run untrusted CSS through PostCSS at runtime, so real-world impact for this project was nil; bumped for hygiene and to clear the Dependabot alert.

## [0.14.0] - 2026-06-07

### Features
- **Inbound webhook HMAC verification** — an HTTP trigger can declare an `hmac` block (`header`, `secret`, `algorithm` `sha256`/`sha1`, `encoding` `hex`/`base64`, optional `prefix`). The gateway verifies the HMAC over the raw request body as a **fail-closed gate** before any rule fires: a bad, missing, or unverifiable signature returns `401` and the rule never evaluates (both fire-and-forget and synchronous routes). Covers GitHub, Shopify, and most generic HMAC webhooks; timestamp-signed schemes (Stripe/Slack) are out of scope. The `secret` accepts a literal, an env ref `${VAR}`, or a KV ref `{@kv.bucket.key}`. New metric `webhook_hmac_verifications_total{result}`. `rule-cli` gains the `http-inbound-hmac` template and an HMAC step in the interactive builder; the web rule builder gains an HMAC section on HTTP triggers.

## [0.13.0] - 2026-06-07

### Features
- **NATS request/reply & HTTP responses** — rules can now answer the caller, not just route onward. Built on a new `respond` action plus a `request` flag on NATS actions; the rule evaluation path is unchanged, only where the result goes:
  - **`respond` action**: returns the evaluated/enriched payload to the caller — written as the HTTP response on an HTTP-triggered rule, or sent via `msg.Respond` on a NATS trigger. Supports an HTTP `statusCode` (default 200), headers, and templated/passthrough/merge payloads.
  - **NATS responder**: a NATS trigger with `reply: true` (optional `queue` for load-balanced responders) subscribes via **core NATS** (not JetStream) and answers each request with a `respond` action. Runs under the `router` feature — no new feature flag.
  - **HTTP↔NATS bridge**: an HTTP-triggered rule with `nats.request: true` (optional `timeout`, default 5s) issues `nc.Request` and returns the reply as the HTTP response (no responder → `503`, timeout → `504`).
  - The gateway serves these synchronously and inline, bypassing the fire-and-forget worker queue; ordinary webhook routes are unaffected.
  - `rule-cli` gains respond support in `new`/`check` and three templates (`http-respond`, `nats-reply`, `http-bridge`); the web rule builder gains the respond action, `reply`/`queue` trigger fields, and `request`/`timeout` NATS-action fields; the WASM tester renders respond output.
- Inbound gateway HTTP paths now support NATS-style wildcards: `*` matches one segment, `>` matches one or more trailing segments (e.g. `/webhooks/*/events`, `/api/>`). Works for both file-loaded and KV-loaded rules. When an exact rule and a wildcard rule both match a request, both fire — same semantics as NATS subjects.

### Improvements
- Unified the inbound gateway HTTP handler: a single catch-all handler now serves both file-loaded and KV-loaded rules, removing the file/KV mode split and the `SetKVMode` wiring.
- `MatchTokens` hot path rewritten to use slice equality instead of `strings.Join` + string compare. Eliminates one allocation per NATS message dispatch on exact-match rules (~5× faster on the microbenchmark).

### Fixes
- `RR_*` environment overrides now apply to keys absent from the config file (e.g. `RR_NATS_USERNAME`, `RR_FEATURES_GATEWAY`). Previously Viper's `AutomaticEnv` only resolved keys already present in the YAML, so credential and feature-flag env vars were silently ignored and file-less, env-only operation didn't work. The documented override keys are now bound explicitly.
- Removed the CLI override flags (`--nats-urls`, `--metrics-enabled`, `--metrics-addr`, `--metrics-path`, `--log-level`): they were bound to a different Viper instance than the config loader used and never took effect. Use the equivalent `RR_*` environment variables instead.
- KV-loaded rules now receive unique throttle/debounce indices. Previously every KV-loaded rule shared index `0`, so two rules in the same phase resolving to the same key collided in the throttle map and one rule's traffic could suppress another's.
- Outbound NATS publishes and HTTP actions are now bound to the consumer's ack-wait window. A slow upstream can no longer outlive redelivery and fire the action twice; if it can't finish in time the message is NAK'd and redelivered cleanly.
- HTTP path / NATS subject wildcards no longer match empty segments: `*` requires a non-empty token, so `/webhooks//events` no longer matches `/webhooks/*/events` (and `a..c` no longer matches `a.*.c`).
- Dropped the templated outbound URL from the `http_outbound_requests_total` and `http_outbound_duration_seconds` metric labels (keeping `status_code`) to prevent unbounded Prometheus cardinality from per-request URLs.
- Removed dead message terminal-error classification that matched standard-library JSON error types the rule engine (which uses `goccy/go-json`) never produces. Unparseable payloads continue to be handled leniently by the engine.
- KV rule watcher no longer spins at 100% CPU when its update channel closes unexpectedly; it now self-heals by re-establishing the watcher with capped exponential backoff and performing a full re-sync.

## [0.12.0] - 2026-05-09

### Features
- Added `publishResponse` to HTTP actions: on a 2xx response, the body (capped at 1 MB) is republished to a NATS subject. Works in the scheduler (cron-poll → NATS) and the gateway/router outbound path (NATS event → HTTP call → NATS result). Subject templates resolve against the trigger context only; publish failures log but do not fail the action.
- Added `schedule-poll` template to `rule-cli` (`rule-cli new --template=schedule-poll`) demonstrating the HTTP-poll-to-NATS pattern.
- Web rule builder: "Publish Response" toggle and subject input added to the HTTP action form.

## [0.11.0] - 2026-04-15

### Features
- **Unified single binary**: consolidated `rule-router`, `http-gateway`, and `rule-scheduler` into a single `rule-router` binary with feature flags (`features.router`, `features.gateway`, `features.scheduler`) and env var overrides (`RR_FEATURES_GATEWAY=true`)
- Removed standalone `cmd/http-gateway` and `cmd/rule-scheduler` binaries

### Improvements
- Simplified broker pipeline and removed redundant subscriptions in gateway
- Rule Builder Web UI: UX improvements including field suggestion input, message inspector, and help modal
- Updated web dependencies
- Fixed and updated benchmarks
- Updated Docker configuration and documentation for unified binary

## [0.10.0] - 2026-03-28

### Features
- Added **Rule Builder Web UI** (`web/`): visual rule creation with live YAML preview, multi-file support, and NATS KV push/pull via WebSocket
- Web UI built with Vue 3 (Vite, composition API SFCs), `@nats-io/nats-core` + `@nats-io/kv` for NATS operations
- Guided form covers full rule format: all trigger types, recursive conditions with nested groups, all action types with forEach/filter/headers/retry/debounce
- Per-file rule organization: assign filenames to group rules, download or push individual files or all at once
- Load existing rules from a NATS KV bucket and edit them in the form
- Dark mode with system theme detection and manual toggle (persisted to localStorage)
- Responsive layout with mobile drawer for YAML preview
- KV rule store support expanded to `rule-scheduler` (cron jobs rebuilt automatically on KV changes)

### Improvements
- `Close()` methods in all apps now use `errors.Join` for proper error unwrapping
- `RuleKVManager.Stop()` reads watcher under mutex for thread safety

## [0.9.0] - 2026-03-22

### Features
- Added **KV Rule Store**: optionally load rules from a NATS KV bucket instead of YAML files, with automatic hot-reload via KV Watch
- Rules pushed to KV are validated, parsed, and hot-swapped into the processor without restart
- JetStream consumers and subscriptions are created/removed dynamically as rule subjects change
- Supported by `rule-router` (NATS trigger rules) and `http-gateway` (both inbound HTTP and outbound NATS-to-HTTP rules)
- Added `rule-cli kv push` command to upload rule files to a NATS KV bucket with validation and dry-run support
- The KV key is the file name without its extension, relative to the pushed directory (e.g., `sensors/tank.yaml` becomes `tank`)
- Added `OutboundSubscriber` interface for dynamic outbound subscription management in `http-gateway`
- Added `Refresh()` to `StreamResolver` for picking up newly created JetStream streams at runtime
- Added `ProcessForSubscription()` to `Processor` for O(1) rule lookup by trigger subject (bypasses pattern matching index)
- Configuration: new `kv.rules` section with `enabled`, `bucket`, and `autoProvision` options
- Added HTTP action support to `rule-scheduler` for outbound API calls on cron schedules
- HTTP actions use configurable retry with exponential backoff and jitter (same logic as `http-gateway`)
- Extracted shared HTTP executor into `internal/httpclient` package, used by both `rule-scheduler` and `http-gateway`
- Added `http.client` configuration section to `rule-scheduler.yaml` (timeout, connection pooling, TLS)
- Added `keyFilter` option for KV cache to selectively watch specific keys per bucket, reducing memory and bandwidth
- Logger rewritten to slog frontend backed by zap, replacing direct zap usage across all applications

### Improvements
- JSON decoding now uses `UseNumber()` to preserve numeric precision, preventing silent data corruption on large integers
- Error comparisons use `errors.Is()` instead of bare `==` or string matching, so wrapped errors are handled correctly
- Auth manager startup jitter now respects context cancellation, preventing goroutines from hanging during shutdown
- Gateway NATS publish derives timeout from the worker context instead of `context.Background()`, respecting shutdown signals
- Added string-splitting cache and parsed KV field cache to reduce repeated allocations in hot paths
- Tuned log levels: routine KV cache hits and rule index lookups moved from info/warn to debug
- Structured log fields standardized across broker, gateway, and rule engine

## [0.8.0] - 2026-03-19
- Added `schedule-basic` template to `rule-cli new` for cron-based schedule rules
- Interactive wizard now supports Schedule (Cron) triggers alongside NATS and HTTP
- Interactive wizard supports building multiple rules into a single file with "Add another rule?" loop
- `rule-cli scaffold` creates per-rule `_rule_N/` test subdirectories for multi-rule YAML files
- `rule-cli test` detects and runs `_rule_N/` per-rule test directories independently
- `rule-cli check` adds `--rule-index` / `-n` flag to select a specific rule in multi-rule files
- Single-rule files retain full backward compatibility with existing flat test directory layout
- `forEach` can now source arrays from KV stores (`forEach: "{@kv.bucket.key}"`) for fan-out patterns
- Enables `rule-scheduler` forEach with KV-managed target lists (no message payload required)

## [0.7.0] - 2026-03-19
- Added `rule-scheduler` application for cron-based scheduled NATS publishing
- New `schedule` trigger type with standard 5-field cron expressions and optional IANA timezone support
- Schedule rules use the same conditions, templates, KV lookups, and time variables as NATS/HTTP rules
- Added `Publish()` method to NATS broker for direct publishing without a subscription manager
- Hot reload (`SIGHUP`) support for schedule rules
- Fixed KV `localCache.enabled` default not being applied when `kv.enabled: true` (defaulting logic ran before config was loaded)
- Prometheus metrics on port `:2114` for scheduler action tracking

## [0.6.0] - 2026-03-16
- Added optional per-rule debounce/throttle for triggers and actions
- Fire-first semantics: first message processed immediately, subsequent messages suppressed for the window duration
- Configurable time window (`debounce.window`) and template-based key (`debounce.key`) on NATS/HTTP triggers and actions
- Per-rule isolation via composite throttle keys prevents cross-rule interference
- New `throttle_suppressed_total` Prometheus metric with phase label (trigger/action)

## [0.5.0] - 2026-02-24
- Added `merge: true` action payload mode for NATS and HTTP actions
- Deep-merges a templated overlay onto the original message, preserving all existing fields
- Supports nested object recursion (nested maps merge rather than replace)
- Works with `forEach` (array element is the merge base)
- New `"merge"` action type metric for Prometheus observability

## [0.4.0] - 2025-11-09
- BREAKING CHANGE
- Variable syntax updated to require {} in all invocations
- Variable support added for condition values 

## [0.3.0] - 2025-11-05
- nats-auth-manager application for JWT lifecycle management

## [0.2.2] - 2025-11-03
- Enhanced Environment Variable Substitution 

## [0.2.1] - 2025-10-30
- Resolved primitive/array wrapping and resolution

## [0.2.0] - 2025-10-30
- Added primitive support for KV Lookups
- JSON path is option for KV Lookups

## [0.1.0] - 2025-10-29

### Added
- Initial release
- Rule-based NATS message routing
- Bidirectional HTTP gateway
- Array processing with forEach
- KV store integration with local cache
- Signature verification
- Rule-cli utility

[1.0.0-rc.2]: https://github.com/skeeeon/rule-router/releases/tag/v1.0.0-rc.2
[1.0.0-rc.1]: https://github.com/skeeeon/rule-router/releases/tag/v1.0.0-rc.1
[0.30.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.30.0
[0.29.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.29.0
[0.28.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.28.0
[0.27.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.27.0
[0.26.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.26.0
[0.25.1]: https://github.com/skeeeon/rule-router/releases/tag/v0.25.1
[0.25.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.25.0
[0.24.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.24.0
[0.23.2]: https://github.com/skeeeon/rule-router/releases/tag/v0.23.2
[0.23.1]: https://github.com/skeeeon/rule-router/releases/tag/v0.23.1
[0.23.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.23.0
[0.22.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.22.0
[0.21.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.21.0
[0.20.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.20.0
[0.19.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.19.0
[0.18.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.18.0
[0.17.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.17.0
[0.16.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.16.0
[0.15.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.15.0
[0.14.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.14.0
[0.13.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.13.0
[0.12.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.12.0
[0.11.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.11.0
[0.10.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.10.0
[0.9.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.9.0
[0.8.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.8.0
[0.7.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.7.0
[0.1.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.1.0
[0.2.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.2.0
[0.2.1]: https://github.com/skeeeon/rule-router/releases/tag/v0.2.1
[0.2.2]: https://github.com/skeeeon/rule-router/releases/tag/v0.2.2
[0.3.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.3.0
[0.4.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.4.0
[0.5.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.5.0
[0.6.0]: https://github.com/skeeeon/rule-router/releases/tag/v0.6.0
