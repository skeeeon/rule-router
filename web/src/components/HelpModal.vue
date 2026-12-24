<script setup>
import { ref, onMounted, onUnmounted } from 'vue'

const emit = defineEmits(['close'])
const activeSection = ref('variables')

function onEscape(e) { if (e.key === 'Escape') emit('close') }
onMounted(() => { document.addEventListener('keydown', onEscape) })
onUnmounted(() => { document.removeEventListener('keydown', onEscape) })
</script>

<template>
  <div class="modal-overlay" @click.self="emit('close')">
    <div class="modal modal-wide help-modal">
      <div class="modal-header">
        <h2>Reference</h2>
        <button class="remove-btn" @click="emit('close')">&times;</button>
      </div>

      <div class="help-tabs">
        <button :class="{ active: activeSection === 'variables' }" @click="activeSection = 'variables'">Variables</button>
        <button :class="{ active: activeSection === 'operators' }" @click="activeSection = 'operators'">Operators</button>
        <button :class="{ active: activeSection === 'templates' }" @click="activeSection = 'templates'">Templates</button>
        <button :class="{ active: activeSection === 'triggers' }" @click="activeSection = 'triggers'">Triggers</button>
      </div>

      <div class="help-content">

        <!-- Variables -->
        <div v-if="activeSection === 'variables'">
          <h3>Message Fields</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">{field}</td><td>Top-level field from message payload</td></tr>
            <tr><td class="mono">{nested.field.path}</td><td>Dot-notation for nested JSON</td></tr>
            <tr><td class="mono">{items.0.name}</td><td>Array index access</td></tr>
          </tbody></table>

          <h3>NATS Context</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">{@subject}</td><td>Full NATS subject</td></tr>
            <tr><td class="mono">{@subject.0}</td><td>Subject token by index</td></tr>
            <tr><td class="mono">{@subject.count}</td><td>Number of subject tokens</td></tr>
          </tbody></table>

          <h3>HTTP Context</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">{@path}</td><td>Full HTTP path</td></tr>
            <tr><td class="mono">{@path.0}</td><td>Path segment by index</td></tr>
            <tr><td class="mono">{@method}</td><td>HTTP method</td></tr>
            <tr><td class="mono">{@header.X-Name}</td><td>Request header value</td></tr>
            <tr><td class="mono">{@query.name}</td><td>Query parameter (case-sensitive)</td></tr>
          </tbody></table>

          <h3>Time &amp; Date</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">{@time.hour}</td><td>Hour (0-23)</td></tr>
            <tr><td class="mono">{@time.minute}</td><td>Minute (0-59)</td></tr>
            <tr><td class="mono">{@day.name}</td><td>Day name (monday-sunday)</td></tr>
            <tr><td class="mono">{@day.number}</td><td>Day number (1-7, Mon=1)</td></tr>
            <tr><td class="mono">{@date.year}</td><td>Full year</td></tr>
            <tr><td class="mono">{@date.month}</td><td>Month (1-12)</td></tr>
            <tr><td class="mono">{@date.day}</td><td>Day of month (1-31)</td></tr>
            <tr><td class="mono">{@date.iso}</td><td>ISO date (2006-01-02)</td></tr>
            <tr><td class="mono">{@timestamp.unix}</td><td>Unix seconds</td></tr>
            <tr><td class="mono">{@timestamp.iso}</td><td>RFC3339 timestamp</td></tr>
          </tbody></table>

          <h3>KV Store</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">{@kv.bucket.key}</td><td>Fetch full value from KV</td></tr>
            <tr><td class="mono">{@kv.bucket.key:path}</td><td>Fetch and extract JSON path</td></tr>
            <tr><td class="mono">{@kv.config.{id}:max}</td><td>Dynamic key from message field</td></tr>
          </tbody></table>

          <h3>Functions</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">{@timestamp()}</td><td>Current RFC3339 timestamp</td></tr>
            <tr><td class="mono">{@uuid4()}</td><td>Random UUID v4</td></tr>
            <tr><td class="mono">{@uuid7()}</td><td>Time-based UUID v7</td></tr>
            <tr><td class="mono">{@random.int(1,100)}</td><td>Random integer, both ends inclusive &mdash; write it <em>unquoted</em></td></tr>
            <tr><td class="mono">{@random.float(-19.4,-17.2,1)}</td><td>Random float, 3rd arg = decimal places &mdash; write it <em>unquoted</em></td></tr>
            <tr><td class="mono">{@random.choice(open,closed)}</td><td>One of the listed values &mdash; write it <em>quoted</em></td></tr>
          </tbody></table>
          <div class="help-note">
            The <span class="mono">random.*</span> functions are for synthetic and fixture data
            (demo telemetry, simulated readings). Use <span class="mono">{@uuid4()}</span> for
            nonces and <span class="mono">{@uuid7()}</span> for correlation ids. Arguments are
            plain literals separated by commas &mdash; no quoting or escaping, so a value cannot
            contain a comma or a space.
          </div>

          <h3>forEach Context</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">{field}</td><td>Field from current array element</td></tr>
            <tr><td class="mono">{@msg.field}</td><td>Field from original root message</td></tr>
          </tbody></table>

          <h3>Other</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">{@signature.valid}</td><td>NKey signature is valid (bool)</td></tr>
            <tr><td class="mono">{@signature.pubkey}</td><td>NKey public key string</td></tr>
            <tr><td class="mono">{@value}</td><td>Root value (primitive messages)</td></tr>
            <tr><td class="mono">{@items}</td><td>Root array (array messages)</td></tr>
            <tr><td class="mono">${ENV_VAR}</td><td>Environment variable (expanded at load time; file rules only, KV rules reject it)</td></tr>
          </tbody></table>

          <div class="help-note">
            Schedule rules have no incoming message — only Time, KV, functions, and date variables are available.
          </div>
        </div>

        <!-- Operators -->
        <div v-if="activeSection === 'operators'">
          <h3>Comparison</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">eq</td><td>Equal</td></tr>
            <tr><td class="mono">neq</td><td>Not equal</td></tr>
            <tr><td class="mono">gt</td><td>Greater than (numeric)</td></tr>
            <tr><td class="mono">lt</td><td>Less than (numeric)</td></tr>
            <tr><td class="mono">gte</td><td>Greater than or equal</td></tr>
            <tr><td class="mono">lte</td><td>Less than or equal</td></tr>
          </tbody></table>

          <h3>String</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">contains</td><td>Field contains substring, or array contains value</td></tr>
            <tr><td class="mono">not_contains</td><td>Field does not contain substring</td></tr>
          </tbody></table>

          <h3>Membership</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">in</td><td>Value is in a list, such as <code>[open, closed]</code></td></tr>
            <tr><td class="mono">not_in</td><td>Value is not in list</td></tr>
          </tbody></table>

          <h3>Special</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">exists</td><td>Field exists (no value needed)</td></tr>
            <tr><td class="mono">not_exists</td><td>Field is missing or null (no value needed)</td></tr>
            <tr><td class="mono">recent</td><td>Timestamp within a duration of now, such as <code>30s</code> or <code>5m</code></td></tr>
          </tbody></table>

          <h3>Array</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">any</td><td>At least one array element matches nested conditions</td></tr>
            <tr><td class="mono">all</td><td>Every array element matches nested conditions</td></tr>
            <tr><td class="mono">none</td><td>No array element matches nested conditions</td></tr>
          </tbody></table>

          <div class="help-note">
            Conditions use AND/OR grouping. Array operators (any, all, none) require nested conditions that evaluate against each element.
          </div>
        </div>

        <!-- Templates -->
        <div v-if="activeSection === 'templates'">
          <h3>Payload Templates</h3>
          <p class="help-text">Action payloads use <code>{variable}</code> syntax. Values are substituted at runtime.</p>

          <h3>Numeric vs String</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">{temperature}</td><td>Unquoted — preserves number type; the action fails if it is missing or not a number</td></tr>
            <tr><td class="mono">"{temperature}"</td><td>Quoted — always a string</td></tr>
          </tbody></table>

          <h3>Payload Modes</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">payload</td><td>Template string rendered as the action body</td></tr>
            <tr><td class="mono">passthrough</td><td>Forward original message unchanged</td></tr>
            <tr><td class="mono">merge</td><td>Deep-merge template overlay onto original message</td></tr>
          </tbody></table>
          <p class="help-text">Passthrough and payload are mutually exclusive. Merge requires a payload.</p>

          <h3>NATS Publish Mode</h3>
          <table class="help-table"><tbody>
            <tr><td class="mono">mode: jetstream</td><td>Acked publish — requires a stream covering the action subject</td></tr>
            <tr><td class="mono">mode: core</td><td>Fire-and-forget core NATS publish — no ack, no stream needed</td></tr>
          </tbody></table>
          <p class="help-text">Omit <code>mode</code> to inherit the global <code>nats.publish.mode</code> config.</p>

          <h3>forEach</h3>
          <p class="help-text">Iterate over an array field, generating one action per element:</p>
          <table class="help-table"><tbody>
            <tr><td class="mono">forEach: "{events}"</td><td>Iterate message array field</td></tr>
            <tr><td class="mono">forEach: "{@kv.b.k}"</td><td>Iterate KV-stored array</td></tr>
          </tbody></table>
          <p class="help-text">Inside forEach, <code>{field}</code> refers to the current element. Use <code>{@msg.field}</code> to access the original root message.</p>

          <h3>Throttle</h3>
          <p class="help-text">Rate-limits a rule. Formerly called <code>debounce</code>; rules using that name no longer load.</p>
          <table class="help-table"><tbody>
            <tr><td class="mono">window</td><td>Window duration (e.g., "5s", "1m")</td></tr>
            <tr><td class="mono">mode: leading</td><td>Default. Fires the first match immediately, drops the rest of the window. Use for alerting.</td></tr>
            <tr><td class="mono">mode: trailing</td><td>Holds the action and emits the last value when the window closes. Actions only. Use for settling state (dials, setpoints).</td></tr>
            <tr><td class="mono">key</td><td>Optional grouping key template (e.g., "{@subject.2}") — one window per resolved value</td></tr>
          </tbody></table>
          <p class="help-text"><strong>Prefer an action throttle.</strong> A throttle on a <em>trigger</em> skips evaluation entirely, so it samples the input stream and can discard the very message that would have matched. Only use one on a rule with no conditions, or where evaluation itself is the cost you want to avoid.</p>
          <p class="help-text">Trailing mode adds up to one window of latency and is at-most-once (the trigger is acknowledged when the window opens). Its window is fixed from the first message, not reset on each one, so a busy key still emits once per window.</p>
        </div>

        <!-- Triggers -->
        <div v-if="activeSection === 'triggers'">
          <h3>NATS Trigger</h3>
          <p class="help-text">Subscribe to NATS subjects. Supports wildcards:</p>
          <table class="help-table"><tbody>
            <tr><td class="mono">sensors.temperature</td><td>Exact subject match</td></tr>
            <tr><td class="mono">sensors.*.room1</td><td>Single-level wildcard</td></tr>
            <tr><td class="mono">sensors.></td><td>Multi-level wildcard (must be last)</td></tr>
            <tr><td class="mono">mode: core</td><td>Subscribe via plain core NATS (at-most-once, no stream needed) instead of a JetStream consumer</td></tr>
            <tr><td class="mono">reply: true</td><td>Request/reply service — subscribe via core NATS and answer via a respond action</td></tr>
            <tr><td class="mono">queue</td><td>Optional queue group to load-balance across core subscribers (reply or mode: core)</td></tr>
          </tbody></table>

          <h3>HTTP Trigger</h3>
          <p class="help-text">Receive HTTP webhooks at a path. Supports NATS-style wildcards (slash-separated):</p>
          <table class="help-table"><tbody>
            <tr><td class="mono">/webhooks/github</td><td>Exact path match (must start with /)</td></tr>
            <tr><td class="mono">/webhooks/*/events</td><td>Single-segment wildcard</td></tr>
            <tr><td class="mono">/api/&gt;</td><td>Multi-segment wildcard (must be last)</td></tr>
            <tr><td class="mono">method</td><td>Optional — defaults to all methods</td></tr>
          </tbody></table>

          <h3>Schedule Trigger</h3>
          <p class="help-text">A 5-field cron expression, or 6 with seconds first. <code>@hourly</code> and <code>@every 5m</code> work too:</p>
          <pre class="help-cron">minute  hour  day-of-month  month  day-of-week</pre>
          <table class="help-table"><tbody>
            <tr><td class="mono">*/5 * * * *</td><td>Every 5 minutes</td></tr>
            <tr><td class="mono">0 8 * * 1-5</td><td>Weekdays at 8:00 AM</td></tr>
            <tr><td class="mono">0 0 * * 0</td><td>Midnight every Sunday</td></tr>
          </tbody></table>
          <p class="help-text">Optional <code>timezone</code> field accepts IANA names (e.g., America/New_York).</p>

          <h3>Request / Reply &amp; Responses</h3>
          <p class="help-text">Beyond fire-and-forget routing, a rule can answer the caller:</p>
          <table class="help-table"><tbody>
            <tr><td class="mono">respond (HTTP trigger)</td><td>Write the evaluated payload back as the HTTP response (statusCode optional, defaults 200)</td></tr>
            <tr><td class="mono">respond (NATS reply:true)</td><td>Send the evaluated payload back via msg.Respond</td></tr>
            <tr><td class="mono">nats + request (HTTP trigger)</td><td>HTTP↔NATS bridge: send a NATS request and return the reply as the HTTP response (timeout defaults 5s; no responder → 503, timeout → 504)</td></tr>
          </tbody></table>

          <h3>Testing Rules</h3>
          <p class="help-text">Download your rules and use the <code>rule-cli</code> for local testing:</p>
          <pre class="help-cron">rule-cli lint --rules ./rules
rule-cli check --rule rule.yaml --message msg.json
rule-cli test --rules ./rules</pre>
        </div>

      </div>
    </div>
  </div>
</template>
