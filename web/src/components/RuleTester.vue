<script setup>
// Runs the rule at the cursor through the engine as you type.
import { ref, computed, watch, onUnmounted } from 'vue'
import { callEvaluateRule, getWasmState } from '../utils/wasm.js'
import { example } from '../utils/document.js'
import { describe, nextRuns, PRESETS } from '../utils/cron.js'

const props = defineProps({
  rule: Object,       // the rule's value, or null when the file has none
  source: String,     // its YAML, alone
  ruleKey: String,    // changes when another rule is shown
})
const emit = defineEmits(['set-cron'])
const message = defineModel('message', { type: String })

const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS']

// Empty means one that fits the rule's trigger.
const subject = ref('')
const path = ref('')
const method = ref('')
// These stay when another rule is shown: rules in a file often share them.
const headers = ref('')
const query = ref('')
const kv = ref('')
const time = ref('')

const result = ref(null)
const error = ref('')
const loading = ref(false) // the first test waits for the engine to download
const broken = ref(false) // the engine does not accept the rule; the editor says why

const trigger = computed(() => props.rule?.trigger || {})
const type = computed(() => ['nats', 'http', 'schedule'].find(t => trigger.value[t]))
const needsMessage = computed(() => type.value === 'nats' && !message.value.trim())

const matchLabel = computed(() => {
  if (type.value === 'schedule') return result.value.matched ? 'Runs' : 'Does not run: a condition is not met'
  return result.value.matched ? 'Matches' : 'Does not match'
})

const schedule = computed(() => trigger.value.schedule || {})
const zone = computed(() => typeof schedule.value.timezone === 'string' ? schedule.value.timezone : '')
const runs = computed(() => nextRuns(schedule.value.cron, 3, zone.value).map(formatRun))

function formatRun(date) {
  const options = { weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }
  if (date.getSeconds()) options.second = '2-digit'
  try {
    return date.toLocaleString(undefined, { ...options, timeZone: zone.value || undefined })
  } catch {
    return date.toLocaleString(undefined, options) // not a zone name yet
  }
}

function formatPayload(payload) {
  if (!payload) return ''
  try {
    return JSON.stringify(JSON.parse(payload), null, 2)
  } catch {
    return payload
  }
}

function readObject(text, what) {
  if (!text.trim()) return {}
  try {
    return JSON.parse(text)
  } catch (e) {
    throw new Error(`${what}: ${e.message}`)
  }
}

function options() {
  // Taken raw, so it can be pasted from a URL. Like the gateway, only the first
  // value of a repeated name is kept.
  const params = {}
  for (const [name, value] of new URLSearchParams(query.value.trim().replace(/^\?/, ''))) {
    if (!(name in params)) params[name] = value
  }
  // The engine ignores a time it cannot read, so say so here.
  const mockTime = time.value.trim()
  if (mockTime && (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/.test(mockTime) || isNaN(Date.parse(mockTime)))) {
    throw new Error('Time: write it like 2026-06-10T14:30:00Z')
  }
  return {
    triggerType: type.value,
    subject: subject.value || example(trigger.value.nats?.subject),
    path: path.value || example(trigger.value.http?.path),
    method: method.value || String(trigger.value.http?.method || 'POST').toUpperCase(),
    headers: readObject(headers.value, 'Headers'),
    query: params,
    kvMock: readObject(kv.value, 'KV data'),
    mockTime,
    ruleIndex: 0,
  }
}

let latest = 0
async function run() {
  const mine = ++latest
  let next = null
  let problem = ''
  if (type.value && !needsMessage.value) {
    try {
      const opts = options()
      loading.value = !getWasmState().ready
      next = await callEvaluateRule(props.source, message.value, opts)
      problem = next.error || ''
    } catch (e) {
      problem = e.message
    }
  }
  if (mine !== latest) return
  loading.value = false
  broken.value = !!next?.validationError
  result.value = broken.value ? null : next
  error.value = problem
}

watch(() => props.ruleKey, () => { subject.value = path.value = method.value = '' })

let timer = null
watch([() => props.source, message, subject, path, method, headers, query, kv, time], () => {
  clearTimeout(timer)
  timer = setTimeout(run, 300)
}, { immediate: true })
onUnmounted(() => clearTimeout(timer))
</script>

<template>
  <section class="rule-tester" aria-label="Test">
    <h2>Test{{ rule?.name ? `: ${rule.name}` : '' }}</h2>

    <p v-if="!type" class="hint">Give the rule a trigger (nats, http or schedule) to test it.</p>

    <template v-else>
      <div v-if="type === 'schedule'" class="field">
        <p class="cron-description">{{ describe(schedule.cron) || 'Not a cron expression yet' }}</p>
        <template v-if="runs.length">
          <p class="hint">Next runs{{ zone ? `, ${zone}` : ', if the server is in your time zone' }}:</p>
          <ul class="next-runs"><li v-for="r in runs" :key="r">{{ r }}</li></ul>
        </template>
        <div class="chips">
          <button v-for="p in PRESETS" :key="p.cron" class="chip" :title="p.cron" @click="emit('set-cron', p.cron)">{{ p.label }}</button>
        </div>
      </div>

      <div v-else class="field">
        <label for="test-message">Sample message</label>
        <textarea id="test-message" v-model="message" class="code-input" rows="7" placeholder='{"temperature": 105}' spellcheck="false"></textarea>
        <p class="hint">Its fields are suggested in the editor when you type {</p>
      </div>

      <div v-if="type === 'nats'" class="field">
        <label for="test-subject">Subject</label>
        <input id="test-subject" v-model="subject" :placeholder="example(trigger.nats.subject)" autocapitalize="off" autocomplete="off" spellcheck="false">
      </div>
      <div v-if="type === 'http'" class="field-row">
        <div class="field">
          <label for="test-path">Path</label>
          <input id="test-path" v-model="path" :placeholder="example(trigger.http.path)" autocapitalize="off" autocomplete="off" spellcheck="false">
        </div>
        <div class="field method">
          <label for="test-method">Method</label>
          <select id="test-method" v-model="method">
            <option value="">{{ trigger.http.method || 'POST' }}</option>
            <option v-for="m in METHODS" :key="m">{{ m }}</option>
          </select>
        </div>
      </div>

      <details class="tester-more">
        <summary>{{ type === 'schedule' ? 'KV data and time' : type === 'http' ? 'Headers, query, KV data and time' : 'Headers, KV data and time' }}</summary>
        <div v-if="type !== 'schedule'" class="field">
          <label for="test-headers">Headers <span class="optional">(JSON)</span></label>
          <textarea id="test-headers" v-model="headers" class="code-input" rows="2" placeholder='{"X-Api-Key": "abc123"}' spellcheck="false"></textarea>
        </div>
        <div v-if="type === 'http'" class="field">
          <label for="test-query">Query string</label>
          <input id="test-query" v-model="query" placeholder="tenant=acme&amp;debug=1" autocapitalize="off" autocomplete="off" spellcheck="false">
        </div>
        <div class="field">
          <label for="test-kv">KV data <span class="optional">(JSON: bucket, key, value)</span></label>
          <textarea id="test-kv" v-model="kv" class="code-input" rows="3" placeholder='{"config": {"thresholds": {"max": 100}}}' spellcheck="false"></textarea>
        </div>
        <div class="field">
          <label for="test-time">Time <span class="optional">(now if empty)</span></label>
          <input id="test-time" v-model="time" placeholder="2026-06-10T14:30:00Z" autocapitalize="off" autocomplete="off" spellcheck="false">
        </div>
      </details>

      <p v-if="needsMessage" class="hint tester-prompt">Paste a sample message to see what this rule does with it.</p>
      <p v-else-if="loading" class="hint tester-prompt">Downloading the rule engine. This can take a moment the first time.</p>
      <p v-if="broken" class="hint tester-prompt">The test runs once the engine accepts the rule.</p>
      <div v-if="error" class="status error">{{ error }}</div>

      <!-- Results -->
      <div v-if="result && !error" class="tester-results" aria-live="polite">
        <div class="tester-match-status" :class="result.matched ? 'matched' : 'not-matched'">
          {{ matchLabel }}
        </div>

        <template v-if="result.matched && result.actions.length > 0">
          <div class="tester-actions-header">
            {{ result.actions.length }} action{{ result.actions.length === 1 ? '' : 's' }}
          </div>

          <div v-for="(action, i) in result.actions" :key="i" class="tester-action-card">
            <div class="tester-action-header">
              <span class="tester-action-label">Action {{ result.actions.length > 1 ? `${i + 1} of ${result.actions.length}` : '' }}</span>
              <span class="tester-action-type">{{ action.type.toUpperCase() }}</span>
              <span v-if="action.deferred" class="tester-action-deferred" title="Held by a trailing-mode throttle">
                DEFERRED
              </span>
            </div>

            <div class="tester-action-fields">
              <div v-if="action.deferred" class="tester-action-field">
                <span class="tester-field-label">Throttle</span>
                <code>held {{ action.deferWindow }} under key "{{ action.deferKey }}"</code>
                <span class="tester-field-note">
                  Trailing mode: in production this fires when the window closes, carrying
                  whichever batch was submitted last. The tester evaluates one message, so
                  the wait is not simulated.
                </span>
              </div>
              <div v-if="action.type === 'nats'" class="tester-action-field">
                <span class="tester-field-label">Subject</span>
                <code>{{ action.subject }}{{ action.mode ? ` (${action.mode})` : '' }}</code>
              </div>
              <div v-if="action.type === 'http'" class="tester-action-field">
                <span class="tester-field-label">URL</span>
                <code>{{ action.method }} {{ action.url }}</code>
              </div>
              <div v-if="action.type === 'respond'" class="tester-action-field">
                <span class="tester-field-label">Status Code</span>
                <code>{{ action.statusCode }}</code>
              </div>
              <div v-if="action.passthrough || action.payload" class="tester-action-field">
                <span class="tester-field-label">Payload</span>
                <pre class="tester-payload">{{ action.passthrough ? '(passthrough)' : formatPayload(action.payload) }}</pre>
              </div>
              <div v-if="action.headers && Object.keys(action.headers).length > 0" class="tester-action-field">
                <span class="tester-field-label">Headers</span>
                <code v-for="(v, k) in action.headers" :key="k" class="tester-header-item">{{ k }}: {{ v }}</code>
              </div>
            </div>
          </div>
        </template>
      </div>
    </template>
  </section>
</template>
