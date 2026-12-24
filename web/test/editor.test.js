import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { join } from 'node:path'
import YAML from 'yaml'
import { readRules, ruleAt, ruleSource, optionsFor, appendRule, removeRule, example, readMarks, placeAt } from '../src/utils/document.js'
import { BLOCKS, fieldsAt } from '../src/utils/schema.js'
import { loadEngine } from './engine.js'

const root = fileURLToPath(new URL('../../', import.meta.url))
const engine = await loadEngine()
if (!engine && process.env.CI) throw new Error('CI must build tester.wasm before these tests')
const needsEngine = { skip: engine ? false : 'tester.wasm is not built' }

const shipped = ['rules', 'cmd/rule-cli/templates'].flatMap(dir =>
  readdirSync(join(root, dir), { recursive: true })
    .filter(f => /\.ya?ml$/.test(f))
    .map(f => ({ name: `${dir}/${f}`.replaceAll('\\', '/'), text: readFileSync(join(root, dir, f), 'utf8').replace(/\r\n/g, '\n') })))

const apply = (text, c) => text.slice(0, c.at) + c.insert + text.slice(c.until ?? c.at)

for (const { name, text } of shipped) {
  test(`${name}: each rule stands alone, and each option can be added`, () => {
    const { rules, problems } = readRules(text)
    assert.deepEqual(problems, [])
    assert.ok(rules.length > 0)
    const before = YAML.parse(text)
    rules.forEach((rule, i) => {
      assert.deepEqual(YAML.parse(ruleSource(text, rule)), [before[i]])
      assert.equal(ruleAt(rules, rule.from), i)

      for (const { key, change } of optionsFor(text, rule)) {
        const next = apply(text, change)
        const after = YAML.parse(next)
        // Only this rule changed, and only by gaining something.
        after.forEach((r, j) => { if (j !== i) assert.deepEqual(r, before[j]) })
        assert.notDeepEqual(after[i], before[i], key)
        assert.ok(next.slice(change.at + change.from, change.at + change.to).length > 0 || change.from === change.to)
        // A browser reads ${VAR} as empty, which some fields refuse.
        if (engine && !text.includes('${')) {
          assert.equal(engine.validateRules(next, false), '', `${key}\n${next}`)
        }
      }
    })
  })
}

test('every key in the schema is one the engine knows', needsEngine, () => {
  // Every way down to a block, nested conditions once.
  const walk = (block, path) => {
    for (const f of BLOCKS[block]) {
      const at = [...path, f]
      const yaml = at.reduceRight((inner, field) => {
        const body = inner ?? readMarks(field.insert).insert
        return `${field.key}:` + (inner === undefined ? body : (field.list ? '\n- ' + inner.replace(/\n/g, '\n  ') : '\n  ' + inner.replace(/\n/g, '\n  ')))
      }, undefined)
      const reason = engine.validateRules('- ' + yaml.replace(/\n/g, '\n  '), false)
      assert.doesNotMatch(reason, /unknown key|not found in type|did not find|cannot unmarshal/, yaml)
      if (f.block && !path.some(p => p.block === f.block)) walk(f.block, at)
    }
  }
  walk('rule', [])
})

test('every key the engine knows is in the schema', () => {
  const go = readFileSync(join(root, 'internal/rule/types.go'), 'utf8')
  const known = new Set(Object.values(BLOCKS).flat().map(f => f.key))
  const missing = [...go.matchAll(/yaml:"(\w+)/g)].map(m => m[1]).filter(k => !known.has(k) && k !== 'debounce') // refused; the old name of throttle
  assert.deepEqual(missing, [])
})

test('the place of the cursor', () => {
  const at = marked => placeAt(marked.replace('|', ''), marked.indexOf('|'))
  assert.deepEqual(at('- na|'), { path: [], typed: 'na', column: 2 })
  assert.deepEqual(at('- trigger:\n    nats:\n      mo|')?.path, ['trigger', 'nats'])
  assert.deepEqual(at('- trigger:\n    nats:\n      mode: co|'), { path: ['trigger', 'nats', 'mode'], value: true, typed: 'co' })
  assert.deepEqual(at('- trigger:\n    nats:\n      subject: a\n  act|')?.path, [])
  assert.deepEqual(at('- trigger: x\n  conditions:\n    items:\n      - field: "{a}"\n        op|')?.path, ['conditions', 'items'])
  assert.deepEqual(at('- conditions:\n    items:\n    - op|')?.path, ['conditions', 'items'])
  assert.equal(at('- action:\n    nats:\n      payload: |\n        hel|'.replace('|\n', '>\n')), null)
  assert.ok(fieldsAt(['conditions', 'items']).some(f => f.key === 'field'))
})

test('an option goes after a comment and before the next rule', () => {
  const text = '- trigger:\n    nats:\n      subject: a # why\n\n# next\n- trigger: {nats: {subject: b}}\n'
  const { rules } = readRules(text)
  const { change } = optionsFor(text, rules[0]).find(o => o.group === 'Trigger' && o.key === 'mode')
  assert.equal(apply(text, change), '- trigger:\n    nats:\n      subject: a # why\n      mode: core\n\n# next\n- trigger: {nats: {subject: b}}\n')
  // Written on one line: nothing can be added inside it.
  assert.ok(!optionsFor(text, rules[1]).some(o => o.group === 'Trigger'))
})

test('a rule is appended after a blank line', () => {
  assert.equal(apply('', appendRule('', '- name: «x»')), '- name: x\n')
  assert.equal(apply('- a: 1\n\n\n', appendRule('- a: 1\n\n\n', '- name: x')), '- a: 1\n\n- name: x\n')
})

test('broken text is reported, not thrown', () => {
  for (const text of ['- a: [', 'rules: []', '- *x', '- 5', '-', 'a: b: c', '\t- x']) {
    const { rules } = readRules(text)
    rules.forEach(r => { ruleSource(text, r); optionsFor(text, r) })
  }
  assert.match(readRules('rules: []').problems[0].message, /list/)
})

test('removing a rule takes its own comment, not the next one', () => {
  const text = '# one\n- a: 1\n\n# two\n- a: 2\n\n# three\n- a: 3\n'
  const without = i => apply(text, removeRule(text, readRules(text).rules, i))
  assert.equal(without(1), '# one\n- a: 1\n\n# three\n- a: 3\n')
  assert.equal(without(2), '# one\n- a: 1\n\n# two\n- a: 2\n\n')
})

test('a trigger pattern gives something to test with', () => {
  assert.equal(example('sensors.*.>'), 'sensors.test.test')
  assert.equal(example('/hooks/*/x'), '/hooks/test/x')
  assert.equal(example(undefined), '')
})
