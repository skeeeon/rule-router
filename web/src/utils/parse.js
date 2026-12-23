// Parse YAML rule files back into form state objects.

import YAML from 'yaml'
import { createRule, createNATSAction, createHTTPAction, createRespondAction, uid } from './state.js'

// Parse a YAML string into an array of form-state rule objects.
// Each rule gets the given filename assigned.
export function parseYamlToRules(yamlString, file = '') {
  const parsed = YAML.parse(yamlString)
  if (!Array.isArray(parsed)) return []
  return parsed.map(raw => rawToRule(raw, file))
}

function rawToRule(raw, file) {
  const rule = createRule(file)
  rule.name = typeof raw.name === 'string' ? raw.name : ''

  // Trigger
  if (raw.trigger?.nats) {
    rule.trigger.type = 'nats'
    rule.trigger.nats.subject = raw.trigger.nats.subject || ''
    rule.trigger.nats.mode = raw.trigger.nats.mode || ''
    rule.trigger.nats.reply = raw.trigger.nats.reply || false
    rule.trigger.nats.queue = raw.trigger.nats.queue || ''
    rule.trigger.nats.throttle = rawToThrottle(raw.trigger.nats)
  } else if (raw.trigger?.http) {
    rule.trigger.type = 'http'
    rule.trigger.http.path = raw.trigger.http.path || ''
    rule.trigger.http.method = raw.trigger.http.method || ''
    rule.trigger.http.throttle = rawToThrottle(raw.trigger.http)
    if (raw.trigger.http.hmac) {
      const h = raw.trigger.http.hmac
      rule.trigger.http.hmac = {
        scheme: h.scheme || '',
        header: h.header || '',
        secret: h.secret || '',
        algorithm: h.algorithm || 'sha256',
        encoding: h.encoding || 'hex',
        prefix: h.prefix || '',
      }
    }
  } else if (raw.trigger?.schedule) {
    rule.trigger.type = 'schedule'
    rule.trigger.schedule.cron = raw.trigger.schedule.cron || ''
    rule.trigger.schedule.timezone = raw.trigger.schedule.timezone || ''
  }

  // Conditions
  if (raw.conditions) {
    rule.conditions = rawToConditions(raw.conditions)
  }

  // Action
  if (raw.action?.nats) {
    rule.action.type = 'nats'
    rule.action.nats = rawToNATSAction(raw.action.nats)
  } else if (raw.action?.http) {
    rule.action.type = 'http'
    rule.action.http = rawToHTTPAction(raw.action.http)
  } else if (raw.action?.respond) {
    rule.action.type = 'respond'
    rule.action.respond = rawToRespondAction(raw.action.respond)
  }

  return rule
}

// rawToThrottle reads a throttle block off a trigger or action. The Go loader
// refuses the former name `debounce`; reading it here means that opening an old
// rule in the builder and saving it fixes it. Returns null
// when neither is present. `owner` is the raw trigger/action object.
function rawToThrottle(owner) {
  const raw = owner?.throttle || owner?.debounce
  if (!raw) return null
  return {
    window: raw.window || '',
    key: raw.key || '',
    mode: raw.mode === 'trailing' ? 'trailing' : 'leading',
  }
}

function rawToConditions(raw) {
  return {
    id: uid(),
    operator: raw.operator || 'and',
    items: (raw.items || []).map(rawToConditionItem),
    groups: (raw.groups || []).map(rawToConditions),
  }
}

function rawToConditionItem(raw) {
  const item = {
    id: uid(),
    field: raw.field || '',
    operator: raw.operator || 'eq',
    value: raw.value ?? '',
    conditions: null,
  }
  if (raw.conditions) {
    item.conditions = rawToConditions(raw.conditions)
  }
  return item
}

function rawToNATSAction(raw) {
  const action = createNATSAction()
  action.subject = raw.subject || ''
  action.mode = raw.mode || ''
  action.payload = raw.payload || ''
  action.passthrough = raw.passthrough || false
  action.merge = raw.merge || false
  action.headers = raw.headers || {}
  action.request = raw.request || false
  action.timeout = raw.timeout || ''
  action.forEach = raw.forEach || ''
  if (raw.filter) {
    action.filter = rawToConditions(raw.filter)
  }
  action.throttle = rawToThrottle(raw)
  return action
}

function rawToRespondAction(raw) {
  const action = createRespondAction()
  action.statusCode = raw.statusCode ?? 200
  action.payload = raw.payload || ''
  action.passthrough = raw.passthrough || false
  action.merge = raw.merge || false
  action.headers = raw.headers || {}
  return action
}

function rawToHTTPAction(raw) {
  const action = createHTTPAction()
  action.url = raw.url || ''
  action.method = raw.method || 'POST'
  action.payload = raw.payload || ''
  action.passthrough = raw.passthrough || false
  action.merge = raw.merge || false
  action.headers = raw.headers || {}
  action.forEach = raw.forEach || ''
  if (raw.retry) {
    action.retry = {
      maxAttempts: raw.retry.maxAttempts || 3,
      initialDelay: raw.retry.initialDelay || '1s',
      maxDelay: raw.retry.maxDelay || '30s',
    }
  }
  if (raw.publishResponse) {
    action.publishResponse = { subject: raw.publishResponse.subject || '' }
  }
  if (raw.filter) {
    action.filter = rawToConditions(raw.filter)
  }
  action.throttle = rawToThrottle(raw)
  return action
}
