import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readRules } from '../src/utils/document.js'
import { locate } from '../src/utils/check.js'

const text = '- name: a\n  condtions: 1\n\n- name: b: c\n'
const at = (reason, source = text) => {
  const { message, from, to } = locate(reason, source, readRules(source).rules)
  return [message, source.slice(from, to)]
}

test('the place of an engine error', () => {
  assert.deepEqual(at('yaml: unmarshal errors:\n  line 2: unknown key "condtions"'), ['unknown key "condtions"', 'condtions: 1'])
  const two = '- name: a\n\n- name: b\n'
  assert.deepEqual(at('rule 1 ("b") in this file is invalid: no trigger', two), ['no trigger', '- name: b'])
  assert.deepEqual(at('rule 1 ("b"): condition on {ts}: bad', two), ['condition on {ts}: bad', '- name: b'])
  assert.deepEqual(at('something else', two), ['something else', two])
  assert.equal(locate('', two, []), null)
})

test('a rule that needs the environment is not called wrong', () => {
  const env = '- name: a\n  action: {http: {url: "${BASE}/x"}}\n'
  assert.equal(locate('rule 0 ("a") in this file is invalid: bad URL', env, readRules(env).rules).unsure, true)
  // A misspelled key is a mistake whatever the environment holds.
  assert.equal(locate('yaml: unmarshal errors:\n  line 1: unknown key "nme"', env, readRules(env).rules).unsure, undefined)
})
