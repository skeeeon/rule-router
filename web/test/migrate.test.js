import { test } from 'node:test'
import assert from 'node:assert/strict'
import YAML from 'yaml'
import { convertSavedRules } from '../src/utils/migrate.js'

// What the form-based builder stored for one rule.
const nats = o => ({ subject: '', mode: '', payload: '', passthrough: false, merge: false, headers: {}, request: false, timeout: '', forEach: '', filter: null, throttle: null, ...o })
const rule = o => ({
  id: 1, name: '', file: '', conditions: null,
  trigger: { type: 'nats', nats: { subject: '', mode: '', reply: false, queue: '', throttle: null }, http: { path: '', method: '', throttle: null, hmac: null }, schedule: { cron: '', timezone: '' } },
  action: { type: 'nats', nats: nats(), http: { ...nats(), url: '', method: 'POST', retry: null, publishResponse: null }, respond: { statusCode: 200, payload: '', headers: {} } },
  ...o,
})

test('rules saved by the form-based builder become files', () => {
  const a = rule({ name: 'A', file: 'tank' })
  a.trigger.nats.subject = 'in.>'
  a.conditions = { operator: 'and', groups: [], items: [
    { field: '{v}', operator: 'gt', value: '30' },
    { field: '{id}', operator: 'eq', value: '"007"' },
    { field: '{s}', operator: 'in', value: 'a, "b, c"' },
  ] }
  a.action.nats = nats({ subject: 'out', payload: '{"v": {v}}', headers: { A: 'b' }, throttle: { window: '5s', key: '', mode: 'trailing' } })
  const b = rule()
  b.trigger.type = 'schedule'
  b.trigger.schedule = { cron: '0 9 * * *', timezone: 'UTC' }
  b.action.type = 'http'
  b.action.http.url = 'https://example.com'

  const files = convertSavedRules(JSON.stringify([a, rule(), b]))
  assert.deepEqual(files.map(f => f.name), ['tank', 'untitled'])
  assert.deepEqual(YAML.parse(files[0].text), [{
    name: 'A',
    trigger: { nats: { subject: 'in.>' } },
    conditions: { operator: 'and', items: [
      { field: '{v}', operator: 'gt', value: 30 },
      { field: '{id}', operator: 'eq', value: '007' },
      { field: '{s}', operator: 'in', value: ['a', 'b, c'] },
    ] },
    action: { nats: { subject: 'out', payload: '{"v": {v}}', headers: { A: 'b' }, throttle: { window: '5s', mode: 'trailing' } } },
  }])
  assert.deepEqual(YAML.parse(files[1].text), [{
    trigger: { schedule: { cron: '0 9 * * *', timezone: 'UTC' } },
    action: { http: { url: 'https://example.com', method: 'POST' } },
  }])
})
