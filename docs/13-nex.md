# Running on Nex

[Nex](https://github.com/synadia-io/nex) runs programs on its nodes and is controlled over NATS. `rule-router` runs on it as a `native` service, with no special build. This page was checked against Nex 0.5.0.

Configure it with environment variables and [store the rules in KV](./08-kv-rule-store.md). The node then holds only the binary and a credentials file, and a rule change needs no redeploy.

---

## Deploy

1. On the node, install the `rule-router` binary and a NATS credentials file that the Nex process can read.
2. Push the rules. This creates the `rules` bucket if it does not exist:

   ```bash
   rule-cli kv push rules/router/ --url nats://nats.example.com:4222 --creds rule-router.creds
   ```

3. Write a `Nexfile`:

   ```yaml
   name: rule-router
   description: NATS rule router
   type: native
   lifecycle: service
   start_request:
     uri: "file:///usr/local/bin/rule-router"
     environment:
       RR_NATS_URLS: "nats://nats.example.com:4222"
       RR_NATS_CREDSFILE: "/etc/nex/rule-router.creds"
       RR_KV_ENABLED: "true"
       RR_KV_RULES_ENABLED: "true"
       RR_KV_BUCKETS: "device_status,customer_data"   # buckets used in {@kv...}; leave out if none
   ```

4. Start it, and check that it is listed:

   ```bash
   nex --namespace default workload start -f Nexfile
   nex --namespace default workload ls
   nats micro ls
   ```

The process gets only the variables in the `Nexfile`, not the node's own environment. Every setting has one; see [Environment variable overrides](./11-configuration.md#environment-variable-overrides). To use a config file on the node instead, add `argv: ["--config", "/etc/nex/rule-router.yaml"]`.

---

## Credentials

Give the router its own credentials file, as above. It does not use the credentials Nex creates for each workload (`NEX_WORKLOAD_NATS_*`). When the node has a signing key, those can publish only to `_INBOX.>`, so no rule could publish.

Do not put a password or token in the `Nexfile`: a credentials file on the node keeps the secret out of the deployment request. `secret://` values need a secret store, and the stock `nex` CLI has none.

## Binary from an object store

Nex can also fetch the binary from a NATS object store. The object's name is the path and the tag joined by `_`:

```bash
nats object put bins ./rule-router --name rule-router_v1
```

```yaml
uri: "nats://bins/rule-router:v1"
```

This was tested on a NATS server without authentication. On a node with a signing key, Nex fetches the binary with the restricted credentials described above, and the start fails with `failed to retrieve artifact`. Use `file://` there.

---

## What to expect

- **The router waits for NATS.** If no server can be reached at startup, it keeps trying, at most 15 seconds apart, and does not exit. `workload ls` shows it as `running` while it waits; the log says `NATS is not reachable`.
- **Other startup errors remove the workload.** Rejected credentials, a missing KV bucket or an account without streams make the router exit. Nex restarts a service twice and removes it at the third exit, and the count does not start again after a healthy run. Fix the cause, then start the workload again.
- **A stop has 5 seconds.** Nex then kills the process. JetStream messages that were not acknowledged are delivered again. Core NATS messages in progress, and actions held by a [trailing throttle](./01-core-concepts.md#4-throttle), can be lost.
- **Run one copy of the scheduler.** Copies share the work of JetStream rules, but each copy runs every cron job. `nex workload clone` without `--stop` leaves two copies. Core NATS rules also run once per copy unless they set `queue`.
- **Ports belong to the node.** Nex does not map ports. Two copies on one node need different `RR_HTTP_SERVER_ADDRESS` and `RR_METRICS_ADDRESS` values. Metrics are off unless you set `RR_METRICS_ENABLED`.
- **A node keeps workloads in memory by default.** Start it with `--state kv` for Nex to restore them after a node restart.
- **Logs** are published on `$NEX.FEED.<namespace>.logs.<workload_id>.stdout`. On a node with a signing key, Nex 0.5.0 is refused permission to publish them, and the NATS server logs a violation for each line. Set `RR_LOGGING_OUTPUTPATH` to a file there.

### Windows nodes

Use a Windows node for trials only. On Nex 0.5.0, `workload stop` does stop the router cleanly, but Nex reports `stop not confirmed` and lists the workload as `stopping`. `workload restart` therefore stops the router and does not start it again. This happens with any program, not only `rule-router`. Start it again with `workload start`.
