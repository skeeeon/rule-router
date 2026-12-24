// What may be written in a rule file, for autocomplete and the "Add" menu. This
// is help, not validation: the engine decides what is valid (validateRules in
// wasm.js). A key missing here still works when typed by hand. Mirrors
// internal/rule/types.go; test/schema.test.js runs every entry through the
// engine, so one that is misspelled or out of date fails there.
//
// insert: the YAML after "key:", for the menu and autocomplete. «…» marks what
//         is selected afterwards.
// block:  the entry's own keys. list: the entry is a list of that block.
// values: what the key accepts, when it is a fixed set.
// when:   whether the option makes sense in this rule (default: yes).

const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS']
const OPERATORS = [
  'eq', 'neq', 'gt', 'lt', 'gte', 'lte', 'contains', 'not_contains', 'in', 'not_in',
  'exists', 'not_exists', 'recent', 'any', 'all', 'none',
]

export const CONDITION = `- field: "{«temperature»}"
  operator: gt
  value: 30`

const CONDITIONS = `
  operator: and
  items:
    ${CONDITION.replace(/\n/g, '\n    ')}`

const actionOf = rule => Object.values(rule.action || {})[0] || {}
const hasMessage = rule => !rule.trigger?.schedule

const PAYLOAD = [
  { key: 'payload', info: 'What to send. Quote text variables: "{name}"',
    insert: ' |\n  {"message": "«text»", "at": "{@timestamp()}"}', when: r => !actionOf(r).passthrough },
  { key: 'passthrough', info: 'Send the incoming message unchanged', insert: ' true', values: ['true'],
    when: r => hasMessage(r) && !actionOf(r).payload && !actionOf(r).merge },
  { key: 'merge', info: 'Add the payload’s fields to the incoming message', insert: ' true', values: ['true'],
    when: r => hasMessage(r) && !actionOf(r).passthrough },
  { key: 'headers', info: 'Extra headers', insert: '\n  «X-Name»: value' },
]

const FOR_EACH = [
  { key: 'forEach', info: 'Run the action once for each element of an array', insert: ' "{«items»}"', when: hasMessage },
  { key: 'filter', info: 'Which elements to act on; same form as conditions', insert: CONDITIONS, block: 'conditions',
    when: r => !!actionOf(r).forEach },
]

const throttle = (block, info) => ({ key: 'throttle', info, insert: '\n  window: «5s»', block })

export const BLOCKS = {
  rule: [
    { key: 'name', info: 'A label, shown in logs and lists', insert: ' «My rule»' },
    { key: 'trigger', info: 'What starts the rule: nats, http or schedule', insert: '\n  nats:\n    subject: "«sensors.>»"', block: 'trigger' },
    { key: 'conditions', info: 'When to act; leave out to act every time', insert: CONDITIONS, block: 'conditions' },
    { key: 'action', info: 'What to do: nats, http or respond', insert: '\n  nats:\n    subject: "«alerts»"', block: 'action' },
  ],

  trigger: [
    { key: 'nats', info: 'A message on a NATS subject', insert: '\n  subject: "«sensors.>»"', block: 'natsTrigger' },
    { key: 'http', info: 'An HTTP request to the gateway', insert: '\n  path: «/webhooks/name»\n  method: POST', block: 'httpTrigger' },
    { key: 'schedule', info: 'A time, as a cron expression', insert: '\n  cron: "«0 * * * *»"', block: 'schedule' },
  ],
  natsTrigger: [
    { key: 'subject', info: 'Subject to listen on; * and > are wildcards', insert: ' "«sensors.>»"' },
    { key: 'mode', info: 'core: no stream needed, but a message can be missed', insert: ' «core»', values: ['jetstream', 'core'],
      when: r => !r.trigger.nats.reply },
    { key: 'reply', info: 'Answer requests; needs a respond action', insert: ' true', values: ['true'],
      when: r => !!r.action?.respond },
    { key: 'queue', info: 'Share messages between instances; core or reply only', insert: ' «workers»',
      when: r => r.trigger.nats.reply || r.trigger.nats.mode === 'core' },
    throttle('triggerThrottle', 'Skip extra messages before the rule is evaluated'),
  ],
  httpTrigger: [
    { key: 'path', info: 'Request path; * and > are wildcards', insert: ' «/webhooks/name»' },
    { key: 'method', info: 'Request method; any if left out', insert: ' «POST»', values: METHODS },
    { key: 'hmac', info: 'Verify the sender’s signature; 401 if it is wrong', block: 'hmac',
      insert: '\n  header: «X-Hub-Signature-256»\n  secret: "{@kv.secrets.webhook}"\n  prefix: "sha256="' },
    throttle('triggerThrottle', 'Skip extra requests before the rule is evaluated'),
  ],
  hmac: [
    { key: 'scheme', info: 'A named format, instead of header, algorithm, encoding and prefix', insert: ' «stripe»',
      values: ['stripe', 'slack', 'standardwebhooks'] },
    { key: 'header', info: 'Header that holds the signature', insert: ' «X-Hub-Signature-256»' },
    { key: 'secret', info: '{@kv.bucket.key}, or ${VAR} in a file rule', insert: ' "{@kv.«secrets.webhook»}"' },
    { key: 'algorithm', info: 'sha256 if left out', insert: ' «sha1»', values: ['sha256', 'sha1'] },
    { key: 'encoding', info: 'hex if left out', insert: ' «base64»', values: ['hex', 'base64'] },
    { key: 'prefix', info: 'Text before the signature in the header', insert: ' "«sha256=»"' },
  ],
  schedule: [
    { key: 'cron', info: '5 fields, or 6 with seconds first; also @hourly, @every 5m', insert: ' "«0 * * * *»"' },
    { key: 'timezone', info: 'IANA name; the server’s own if left out', insert: ' «America/New_York»' },
  ],

  conditions: [
    { key: 'operator', info: 'Whether all or any of the items must match', insert: ' «and»', values: ['and', 'or'] },
    { key: 'items', info: 'The conditions', insert: `\n  ${CONDITION.replace(/\n/g, '\n  ')}`, block: 'condition', list: true },
    { key: 'groups', info: 'Nested groups with their own and/or', block: 'conditions', list: true,
      insert: `\n  - operator: or\n    items:\n      ${CONDITION.replace(/\n/g, '\n      ')}` },
  ],
  condition: [
    { key: 'field', info: 'The value to test, in braces', insert: ' "{«temperature»}"' },
    { key: 'operator', info: 'How to compare', insert: ' «eq»', values: OPERATORS },
    { key: 'value', info: 'Text, number, true/false, {variable}; a list for in; a duration for recent', insert: ' «30»' },
    { key: 'conditions', info: 'For any, all and none: what each element must match', insert: CONDITIONS, block: 'conditions' },
  ],

  action: [
    { key: 'nats', info: 'Publish a NATS message', insert: '\n  subject: "«alerts»"', block: 'natsAction' },
    { key: 'http', info: 'Send an HTTP request', insert: '\n  url: «https://example.com/hook»\n  method: POST', block: 'httpAction' },
    { key: 'respond', info: 'Answer the HTTP request or NATS request', insert: '\n  payload: |\n    {"status": "«ok»"}', block: 'respond' },
  ],
  natsAction: [
    { key: 'subject', info: 'Subject to publish to; a variable must be one token', insert: ' "«alerts»"' },
    ...PAYLOAD,
    ...FOR_EACH,
    { key: 'mode', info: 'core or jetstream, instead of the configured default', insert: ' «core»', values: ['jetstream', 'core'] },
    { key: 'request', info: 'Return the NATS reply as the HTTP response', insert: ' true', values: ['true'],
      when: r => !!r.trigger?.http },
    { key: 'timeout', info: 'How long to wait for the reply; 5s if left out', insert: ' «3s»', when: r => !!actionOf(r).request },
    throttle('throttle', 'Limit how often the action runs'),
  ],
  httpAction: [
    { key: 'url', info: 'Address to call; no variables in the host', insert: ' «https://example.com/hook»' },
    { key: 'method', info: 'Request method', insert: ' «POST»', values: METHODS },
    ...PAYLOAD,
    ...FOR_EACH,
    { key: 'retry', info: 'Try again when the request fails', insert: '\n  maxAttempts: «3»\n  initialDelay: 1s\n  maxDelay: 30s', block: 'retry' },
    { key: 'publishResponse', info: 'Publish the response body to NATS', insert: '\n  subject: «api.response»', block: 'publishResponse' },
    throttle('throttle', 'Limit how often the action runs'),
  ],
  respond: [
    { key: 'statusCode', info: 'HTTP status; 200 if left out', insert: ' «201»' },
    ...PAYLOAD,
  ],

  triggerThrottle: [
    { key: 'window', info: 'Length of the window: 5s, 1m', insert: ' «5s»' },
    { key: 'key', info: 'One window for each value of this', insert: ' "{«@subject.1»}"' },
  ],
  throttle: [
    { key: 'window', info: 'Length of the window: 5s, 1m', insert: ' «5s»' },
    { key: 'mode', info: 'leading: first in the window. trailing: last, when it closes', insert: ' «trailing»', values: ['leading', 'trailing'] },
    { key: 'key', info: 'One window for each value of this', insert: ' "{«@subject.1»}"' },
  ],
  retry: [
    { key: 'maxAttempts', info: 'Attempts in total', insert: ' «3»' },
    { key: 'initialDelay', info: 'Wait before the first retry', insert: ' «1s»' },
    { key: 'maxDelay', info: 'Longest wait between retries', insert: ' «30s»' },
  ],
  publishResponse: [
    { key: 'subject', info: 'Subject to publish the response to', insert: ' «api.response»' },
  ],
}

// The keys that may appear under a path such as ['action', 'nats', 'throttle'].
export function fieldsAt(path) {
  let block = 'rule'
  for (const key of path) {
    block = BLOCKS[block].find(f => f.key === key)?.block
    if (!block) return []
  }
  return BLOCKS[block]
}
