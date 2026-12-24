// Converts rules saved by the form-based builder (up to v0.27, localStorage key
// "ruleBuilder.rules") into files of YAML. Nothing else uses this; delete it, and
// its call in storage.js, once nobody can still have rules saved that way.

import { Document, Scalar, visit } from 'yaml'

// saved: the JSON that builder stored. Returns [{ name, text }].
export function convertSavedRules(saved) {
  const byFile = new Map()
  for (const rule of JSON.parse(saved)) {
    if (isBlank(rule)) continue
    const name = rule.file || 'untitled'
    byFile.set(name, [...(byFile.get(name) || []), rule])
  }
  return [...byFile].map(([name, rules]) => ({ name, text: rulesToYaml(rules) }))
}

// The empty rule every new session started with.
function isBlank(r) {
  return !(r.name || r.conditions || r.trigger.nats.subject || r.trigger.http.path
    || r.trigger.schedule.cron || r.action.nats.subject || r.action.http.url
    || r.action.respond?.payload)
}

function rulesToYaml(rules) {
  if (!rules.length) return ''
  // One document per rule, so that there is a blank line between them.
  return rules.map(r => stringify([ruleToObject(r)])).join('\n')
}

function stringify(value) {
  const doc = new Document(value)
  visit(doc, {
    Pair(_, pair) {
      const key = pair.key?.value
      const v = pair.value
      if (typeof v?.value !== 'string') return
      if (key === 'payload' && /[\n"]/.test(v.value)) v.type = Scalar.BLOCK_LITERAL
      // Quote what people read as a template or a pattern, and every text value
      // in a condition: YAML versions disagree on which bare words are text.
      else if (key === 'value' || /[{}*>:#]/.test(v.value)) v.type = Scalar.QUOTE_DOUBLE
    },
    Seq(key, seq) {
      for (const item of seq.items) {
        if (typeof item?.value === 'string') item.type = Scalar.QUOTE_DOUBLE
      }
      // A plain list of values reads best on one line.
      if (key === 'value' && seq.items.length && seq.items.every(i => 'value' in i)) seq.flow = true
    },
  })
  return doc.toString({ lineWidth: 0, flowCollectionPadding: false })
}

function ruleToObject(rule) {
  const out = {}
  const name = (rule.name || '').trim()
  if (name) out.name = name
  out.trigger = triggerToObject(rule.trigger)
  if (hasConditions(rule.conditions)) out.conditions = conditionsToObject(rule.conditions)
  out.action = actionToObject(rule.action)
  return out
}

// Copies the named fields that are set.
function pick(source, keys, out = {}) {
  for (const k of keys) {
    if (source[k]) out[k] = source[k]
  }
  return out
}

function triggerToObject(trigger) {
  if (trigger.type === 'schedule') {
    return { schedule: { cron: trigger.schedule.cron, ...pick(trigger.schedule, ['timezone']) } }
  }
  if (trigger.type === 'http') {
    const t = trigger.http
    const out = { path: t.path, ...pick(t, ['method']) }
    if (t.hmac) out.hmac = hmacToObject(t.hmac)
    if (t.throttle) out.throttle = throttleToObject(t.throttle)
    return { http: out }
  }
  const t = trigger.nats
  const out = { subject: t.subject }
  if (t.reply) out.reply = true
  else if (t.mode) out.mode = t.mode
  // Only a core subscription can have a queue. The field is hidden otherwise.
  if (t.queue && (t.reply || t.mode === 'core')) out.queue = t.queue
  if (t.throttle) out.throttle = throttleToObject(t.throttle)
  return { nats: out }
}

function hmacToObject(hmac) {
  // A named scheme fixes everything but the secret.
  if (hmac.scheme) return { scheme: hmac.scheme, secret: hmac.secret }
  const out = { header: hmac.header, secret: hmac.secret }
  if (hmac.algorithm !== 'sha256') out.algorithm = hmac.algorithm
  if (hmac.encoding !== 'hex') out.encoding = hmac.encoding
  return pick(hmac, ['prefix'], out)
}

function throttleToObject(throttle) {
  const out = { window: throttle.window }
  // 'leading' is the engine's default.
  if (throttle.mode === 'trailing') out.mode = 'trailing'
  return pick(throttle, ['key'], out)
}

function conditionsToObject(cond) {
  const out = { operator: cond.operator }
  if (cond.items?.length) out.items = cond.items.map(itemToObject)
  if (cond.groups?.length) out.groups = cond.groups.map(conditionsToObject)
  return out
}

function itemToObject(item) {
  const out = { field: item.field, operator: item.operator }
  if (['any', 'all', 'none'].includes(item.operator)) {
    if (item.conditions) out.conditions = conditionsToObject(item.conditions)
  } else if (['in', 'not_in'].includes(item.operator)) {
    out.value = parseList(item.value)
  } else if (!['exists', 'not_exists'].includes(item.operator)) {
    const value = parseValue(item.value)
    // A duration is text even when only its digits have been typed so far.
    if (value !== undefined) out.value = item.operator === 'recent' ? String(value) : value
  }
  return out
}

function actionToObject(action) {
  if (action.type === 'respond') {
    const a = action.respond
    const out = {}
    if (a.statusCode && a.statusCode !== 200) out.statusCode = a.statusCode
    return { respond: payloadAndHeaders(a, out) }
  }

  const a = action.type === 'http' ? action.http : action.nats
  const out = {}
  if (a.forEach) {
    out.forEach = a.forEach
    if (hasConditions(a.filter)) out.filter = conditionsToObject(a.filter)
  }

  if (action.type === 'http') {
    out.url = a.url
    out.method = a.method
    payloadAndHeaders(a, out)
    if (a.retry) {
      out.retry = { maxAttempts: a.retry.maxAttempts, ...pick(a.retry, ['initialDelay', 'maxDelay']) }
    }
    if (a.publishResponse) out.publishResponse = { subject: a.publishResponse.subject }
    if (a.throttle) out.throttle = throttleToObject(a.throttle)
    return { http: out }
  }

  out.subject = a.subject
  pick(a, ['mode'], out)
  if (a.request) {
    out.request = true
    pick(a, ['timeout'], out)
  }
  payloadAndHeaders(a, out)
  if (a.throttle) out.throttle = throttleToObject(a.throttle)
  return { nats: out }
}

function payloadAndHeaders(a, out) {
  if (a.passthrough) {
    out.passthrough = true
  } else {
    if (a.merge) out.merge = true
    if (a.payload?.trim()) out.payload = a.payload
  }
  const headers = Object.entries(a.headers || {}).filter(([name]) => name.trim())
  if (headers.length) out.headers = Object.fromEntries(headers)
  return out
}

function hasConditions(cond) {
  return !!cond && (cond.items?.length > 0 || cond.groups?.length > 0)
}

// Condition values were typed into a text box, where double quotes forced text.
const NUMBER = /^-?(0|[1-9]\d*)(\.\d+)?(e[+-]?\d+)?$/i

function parseValue(text) {
  if (typeof text !== 'string') return text ?? undefined
  if (text === '') return undefined
  if (text.length >= 2 && text.startsWith('"') && text.endsWith('"')) return text.slice(1, -1)
  if (text === 'true' || text === 'false') return text === 'true'
  if (NUMBER.test(text) && Math.abs(Number(text)) <= Number.MAX_SAFE_INTEGER) return Number(text)
  return text
}

function parseList(text) {
  if (Array.isArray(text)) return text
  const parts = (String(text ?? '').match(/\s*"[^"]*"\s*(?=,|$)|[^,]+/g) || [])
    .map(p => parseValue(p.trim()))
    .filter(v => v !== undefined)
  if (parts.length === 1 && /^\{.*\}$/.test(parts[0])) return parts[0]
  return parts
}
