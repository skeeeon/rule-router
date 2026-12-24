// Client-side validation mirroring internal/rule/loader.go

import { CronExpressionParser } from 'cron-parser'

export const VALID_OPERATORS = [
  'eq', 'neq', 'gt', 'lt', 'gte', 'lte',
  'contains', 'not_contains',
  'in', 'not_in',
  'exists', 'not_exists', 'recent',
  'any', 'all', 'none',
]

export const ARRAY_OPERATORS = ['any', 'all', 'none']

export const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS']

export function validateRule(rule) {
  const errors = []
  validateTrigger(rule.trigger, errors)
  if (rule.conditions) {
    validateConditions(rule.conditions, 'conditions', errors)
  }
  validateAction(rule.action, errors)
  validateTriggerActionCompat(rule.trigger, rule.action, errors)
  return errors
}

// Mirrors loader.validateTriggerActionCompatibility: the request/reply pairing rules.
function validateTriggerActionCompat(trigger, action, errors) {
  const natsReply = trigger.type === 'nats' && trigger.nats.reply

  if (action.type === 'respond' && trigger.type !== 'http' && !natsReply) {
    errors.push({ path: 'action.respond', message: 'Respond action requires an HTTP trigger or a NATS trigger with Request/Reply enabled' })
  }
  if (natsReply && action.type !== 'respond') {
    errors.push({ path: 'trigger.nats.reply', message: 'A Request/Reply NATS trigger requires a respond action' })
  }
  if (action.type === 'nats' && action.nats.request && trigger.type !== 'http') {
    errors.push({ path: 'action.nats.request', message: 'Request/Reply on a NATS action is only supported on HTTP triggers (the bridge)' })
  }
}

function validateTrigger(trigger, errors) {
  if (trigger.type === 'nats') {
    if (!trigger.nats.subject) {
      errors.push({ path: 'trigger.nats.subject', message: 'Subject is required' })
    } else if (!rejectTriggerTemplate(trigger.nats.subject, 'trigger.nats.subject', '.', '@subject', errors)) {
      validateNATSSubject(trigger.nats.subject, 'trigger.nats.subject', errors)
    }
    if (trigger.nats.mode && !['jetstream', 'core'].includes(trigger.nats.mode)) {
      errors.push({ path: 'trigger.nats.mode', message: "Mode must be 'jetstream' or 'core'" })
    }
    if (trigger.nats.reply && trigger.nats.mode === 'jetstream') {
      errors.push({ path: 'trigger.nats.mode', message: 'A Request/Reply trigger uses core transport and cannot set JetStream mode' })
    }
    if (trigger.nats.queue && !trigger.nats.reply && trigger.nats.mode !== 'core') {
      errors.push({ path: 'trigger.nats.queue', message: 'Queue requires a core subscription (Request/Reply or Core NATS mode)' })
    }
    if (trigger.nats.throttle) {
      validateThrottle(trigger.nats.throttle, 'trigger.nats.throttle', errors)
    }
  } else if (trigger.type === 'http') {
    if (!trigger.http.path) {
      errors.push({ path: 'trigger.http.path', message: 'Path is required' })
    } else if (!rejectTriggerTemplate(trigger.http.path, 'trigger.http.path', '/', '@path', errors)) {
      validateHTTPPath(trigger.http.path, 'trigger.http.path', errors)
    }
    if (trigger.http.method && !HTTP_METHODS.includes(trigger.http.method.toUpperCase())) {
      errors.push({ path: 'trigger.http.method', message: 'Invalid HTTP method' })
    }
    if (trigger.http.throttle) {
      validateThrottle(trigger.http.throttle, 'trigger.http.throttle', errors)
    }
    if (trigger.http.hmac) {
      validateHMAC(trigger.http.hmac, 'trigger.http.hmac', errors)
    }
  } else if (trigger.type === 'schedule') {
    if (!trigger.schedule.cron) {
      errors.push({ path: 'trigger.schedule.cron', message: 'Cron expression is required' })
    } else {
      const cronErr = cronParseError(trigger.schedule.cron)
      if (cronErr) {
        errors.push({ path: 'trigger.schedule.cron', message: cronErr })
      }
    }
  }
}

function validateAction(action, errors) {
  if (action.type === 'nats') {
    const a = action.nats
    if (!a.subject) {
      errors.push({ path: 'action.nats.subject', message: 'Subject is required' })
    }
    if (a.mode && !['jetstream', 'core'].includes(a.mode)) {
      errors.push({ path: 'action.nats.mode', message: "Mode must be 'jetstream' or 'core'" })
    }
    if (a.passthrough && a.payload) {
      errors.push({ path: 'action.nats.payload', message: 'Passthrough is enabled — remove payload or disable passthrough' })
    }
    if (a.passthrough && a.merge) {
      errors.push({ path: 'action.nats.merge', message: 'Passthrough and merge are mutually exclusive' })
    }
    if (a.forEach) {
      validateForEach(a.forEach, 'action.nats.forEach', errors)
    }
    if (a.filter) {
      validateConditions(a.filter, 'action.nats.filter', errors)
    }
    if (a.throttle) {
      validateThrottle(a.throttle, 'action.nats.throttle', errors, true)
      if (a.request && a.throttle.mode === 'trailing') {
        errors.push({ path: 'action.nats.throttle.mode', message: 'Request/Reply returns the reply synchronously and cannot use trailing mode' })
      }
    }
    if (a.timeout) {
      if (!a.request) {
        errors.push({ path: 'action.nats.timeout', message: 'Timeout is only valid with Request/Reply enabled' })
      } else if (!isValidDuration(a.timeout)) {
        errors.push({ path: 'action.nats.timeout', message: 'Invalid duration (e.g., "3s", "500ms")' })
      }
    }
  } else if (action.type === 'http') {
    const a = action.http
    if (!a.url) {
      errors.push({ path: 'action.http.url', message: 'URL is required' })
      // ${ENV} is expanded at load, so only {variables} are kept out of the host.
    } else if (!/^(\$\{|https?:\/\/([^{}/?#\s]|\$\{\w+\})+([/?#]|$))/.test(a.url)) {
      errors.push({ path: 'action.http.url', message: 'URL must start with http:// or https:// and a host, without {variables} in either' })
    }
    if (!a.method) {
      errors.push({ path: 'action.http.method', message: 'Method is required' })
    } else if (!HTTP_METHODS.includes(a.method.toUpperCase())) {
      errors.push({ path: 'action.http.method', message: 'Invalid HTTP method' })
    }
    if (a.passthrough && a.payload) {
      errors.push({ path: 'action.http.payload', message: 'Passthrough is enabled — remove payload or disable passthrough' })
    }
    if (a.passthrough && a.merge) {
      errors.push({ path: 'action.http.merge', message: 'Passthrough and merge are mutually exclusive' })
    }
    if (a.forEach) {
      validateForEach(a.forEach, 'action.http.forEach', errors)
    }
    if (a.filter) {
      validateConditions(a.filter, 'action.http.filter', errors)
    }
    if (a.retry) {
      if (a.retry.maxAttempts < 1) {
        errors.push({ path: 'action.http.retry.maxAttempts', message: 'Must be at least 1' })
      }
      if (a.retry.initialDelay && !isValidDuration(a.retry.initialDelay)) {
        errors.push({ path: 'action.http.retry.initialDelay', message: 'Invalid duration (e.g., "1s", "500ms")' })
      }
      if (a.retry.maxDelay && !isValidDuration(a.retry.maxDelay)) {
        errors.push({ path: 'action.http.retry.maxDelay', message: 'Invalid duration (e.g., "30s")' })
      }
    }
    if (a.publishResponse && !a.publishResponse.subject) {
      errors.push({ path: 'action.http.publishResponse.subject', message: 'Subject is required when publishResponse is enabled' })
    }
    if (a.throttle) {
      validateThrottle(a.throttle, 'action.http.throttle', errors, true)
    }
  } else if (action.type === 'respond') {
    const a = action.respond
    if (a.passthrough && a.payload) {
      errors.push({ path: 'action.respond.payload', message: 'Passthrough is enabled — remove payload or disable passthrough' })
    }
    if (a.passthrough && a.merge) {
      errors.push({ path: 'action.respond.merge', message: 'Passthrough and merge are mutually exclusive' })
    }
    if (a.statusCode !== '' && a.statusCode !== null && a.statusCode !== undefined && a.statusCode !== 0) {
      const code = Number(a.statusCode)
      if (!Number.isInteger(code) || code < 100 || code > 599) {
        errors.push({ path: 'action.respond.statusCode', message: 'Status code must be between 100 and 599' })
      }
    }
  }
}

function validateConditions(cond, prefix, errors) {
  if (!cond.operator || !['and', 'or'].includes(cond.operator)) {
    errors.push({ path: `${prefix}.operator`, message: 'Operator must be "and" or "or"' })
  }
  if (cond.items) {
    for (let i = 0; i < cond.items.length; i++) {
      validateConditionItem(cond.items[i], `${prefix}.items.${i}`, errors)
    }
  }
  if (cond.groups) {
    for (let i = 0; i < cond.groups.length; i++) {
      validateConditions(cond.groups[i], `${prefix}.groups.${i}`, errors)
    }
  }
}

function validateConditionItem(item, prefix, errors) {
  if (!item.field) {
    errors.push({ path: `${prefix}.field`, message: 'Field is required' })
  } else if (!isTemplateField(item.field)) {
    errors.push({ path: `${prefix}.field`, message: 'Field must use template syntax: {field}' })
  }
  if (!VALID_OPERATORS.includes(item.operator)) {
    errors.push({ path: `${prefix}.operator`, message: 'Invalid operator' })
  }
  if (ARRAY_OPERATORS.includes(item.operator)) {
    if (!item.conditions || (!item.conditions.items?.length && !item.conditions.groups?.length)) {
      errors.push({ path: `${prefix}.conditions`, message: `${item.operator} operator requires nested conditions` })
    } else {
      validateConditions(item.conditions, `${prefix}.conditions`, errors)
    }
  } else if (['in', 'not_in'].includes(item.operator)) {
    if (!Array.isArray(item.value) || item.value.length === 0) {
      errors.push({ path: `${prefix}.value`, message: `${item.operator} requires a comma-separated list of values` })
    }
  } else if (!['exists', 'not_exists'].includes(item.operator)) {
    if (item.value === '' || item.value === null || item.value === undefined) {
      errors.push({ path: `${prefix}.value`, message: 'Value is required' })
    }
  }
}

const HMAC_SCHEMES = ['stripe', 'slack', 'standardwebhooks']

// Mirrors loader.validateHMACConfig: syntax only. The secret is deliberately
// NOT required — an unset ${ENV} fails closed at the gateway gate (401)
// rather than refusing to load the rule.
function validateHMAC(hmac, prefix, errors) {
  if (hmac.scheme) {
    // A named scheme fixes header/algorithm/encoding/prefix; yaml.js omits them.
    if (!HMAC_SCHEMES.includes(hmac.scheme)) {
      errors.push({ path: `${prefix}.scheme`, message: `Scheme must be one of ${HMAC_SCHEMES.join(', ')}` })
    }
    return
  }
  if (!hmac.header) {
    errors.push({ path: `${prefix}.header`, message: 'Signature header is required' })
  }
  if (hmac.algorithm && !['sha256', 'sha1'].includes(hmac.algorithm)) {
    errors.push({ path: `${prefix}.algorithm`, message: 'Algorithm must be sha256 or sha1' })
  }
  if (hmac.encoding && !['hex', 'base64'].includes(hmac.encoding)) {
    errors.push({ path: `${prefix}.encoding`, message: 'Encoding must be hex or base64' })
  }
}

// allowTrailing mirrors the Go loader: trailing mode is actions-only, because a
// trigger throttle exists to skip evaluation and cannot do that while holding a
// message.
function validateThrottle(throttle, prefix, errors, allowTrailing = false) {
  if (!throttle.window) {
    errors.push({ path: `${prefix}.window`, message: 'Window is required' })
  } else if (!isValidDuration(throttle.window)) {
    errors.push({ path: `${prefix}.window`, message: 'Invalid duration (e.g., "5s", "1m")' })
  }
  if (throttle.mode && !['leading', 'trailing'].includes(throttle.mode)) {
    errors.push({ path: `${prefix}.mode`, message: 'Mode must be leading or trailing' })
  }
  if (throttle.mode === 'trailing' && !allowTrailing) {
    errors.push({ path: `${prefix}.mode`, message: 'Trailing mode is only valid on actions' })
  }
}

function validateForEach(forEach, path, errors) {
  if (!isTemplateField(forEach)) {
    errors.push({ path, message: 'forEach must use template syntax: {field}' })
  }
}

// Mirrors internal/rule/loader.go::validateNoTriggerTemplate. Triggers are
// matched literally — templates only expand in actions — so a brace in a
// trigger subject or path is a rule that can never fire. Returns true when it
// pushed an error, so the caller can skip the syntax checks that would follow.
function rejectTriggerTemplate(pattern, path, sep, ctxVar, errors) {
  if (!/[{}]/.test(pattern)) return false

  // Collapse each {...} span first so a template's own dots don't split tokens.
  let body = pattern.replace(/\{[^{}]*\}/g, '{}')
  let prefix = ''
  if (sep === '/') {
    prefix = '/'
    body = body.replace(/^\/+/, '').replace(/\/+$/, '')
  }
  let first = -1
  const tokens = body.split(sep).map((t, i) => {
    if (!/[{}]/.test(t)) return t
    if (first < 0) first = i
    return '*'
  })
  const example = prefix + tokens.join(sep)

  errors.push({
    path,
    message: `Templates aren't expanded in triggers — use a wildcard (e.g. ${example}) and read the token with {${ctxVar}.${first}} in the action`,
  })
  return true
}

function validateNATSSubject(subject, path, errors) {
  const tokens = subject.split('.')
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i]
    if (t === '') {
      errors.push({ path, message: 'Subject cannot have empty tokens (..)' })
      return
    }
    if (t === '>' && i !== tokens.length - 1) {
      errors.push({ path, message: '> wildcard must be the last token' })
      return
    }
    if (t.includes('*') && t !== '*') {
      errors.push({ path, message: '* wildcard must be a full token' })
      return
    }
  }
}

// Mirrors internal/rule/path_matcher.go::ValidatePathPattern.
function validateHTTPPath(httpPath, path, errors) {
  if (!httpPath.startsWith('/')) {
    errors.push({ path, message: 'Path must start with /' })
    return
  }
  const trimmed = httpPath.replace(/^\/+/, '').replace(/\/+$/, '')
  if (trimmed === '') return // "/" is valid
  const tokens = trimmed.split('/')
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i]
    if (t === '') {
      errors.push({ path, message: 'Path cannot have empty segments (//)' })
      return
    }
    if (t === '>' && i !== tokens.length - 1) {
      errors.push({ path, message: '> wildcard must be the last segment' })
      return
    }
    if (t !== '*' && t !== '>' && (t.includes('*') || t.includes('>'))) {
      errors.push({ path, message: 'Wildcard must be a full segment (e.g. /webhooks/*/events)' })
      return
    }
  }
}

// --- Helpers ---

function isTemplateField(s) {
  return s.includes('{') && s.includes('}')
}

function cronParseError(cron) {
  try {
    CronExpressionParser.parse(cron.trim())
    return null
  } catch (e) {
    return e?.message || 'Invalid cron expression'
  }
}

function isValidDuration(s) {
  return /^\d+(\.\d+)?(ns|us|ms|s|m|h)$/.test(s)
}
