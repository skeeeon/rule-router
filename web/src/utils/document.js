// Reads a rule file's text: where each rule is, what it does, and where an
// option can be added. The text is what the user edits, so nothing here ever
// rewrites it; it only finds positions.

import { parseDocument, visit, stringify, isMap, isSeq } from 'yaml'
import { fieldsAt, CONDITION } from './schema.js'

export const lineStart = (text, pos) => text.lastIndexOf('\n', pos - 1) + 1

// { rules: [{ from, to, value, node }], problems: [{ message, from, to }] }
export function readRules(text) {
  const doc = parseDocument(text, { keepSourceTokens: true, prettyErrors: false })
  const problems = doc.errors.map(e => ({ message: e.message, from: e.pos[0], to: e.pos[1] }))
  const list = doc.contents
  if (!isSeq(list)) {
    if (list && !problems.length) {
      problems.push({ message: 'A rule file is a list: start each rule with "- "', from: 0, to: text.indexOf('\n') + 1 || text.length })
    }
    return { doc, rules: [], problems }
  }

  const rules = list.items.map((node, i) => {
    // The dash belongs to the list, not to the rule after it.
    const dash = list.srcToken?.items?.[i]?.start?.find(t => t.type === 'seq-item-ind')
    return { node, from: lineStart(text, dash ? dash.offset : node.range?.[0] ?? 0), onItsOwn: !!dash }
  })
  rules.forEach((r, i) => {
    r.to = i + 1 < rules.length ? rules[i + 1].from : text.length
    try {
      r.value = r.node.toJS(doc) || {}
    } catch {
      r.value = {} // an alias with no anchor, while it is being typed
    }
    if (typeof r.value !== 'object') r.value = {}
  })
  return { doc, rules, problems }
}

export function ruleAt(rules, pos) {
  const i = rules.findIndex(r => pos < r.to)
  return i >= 0 ? i : rules.length - 1
}

// The text of one rule alone, so that a mistake in another rule of the file does
// not stop this one from being tested.
export function ruleSource(text, rule) {
  let usesAlias = false
  visit(rule.node, { Alias() { usesAlias = true; return visit.BREAK } })
  return rule.onItsOwn && !usesAlias ? text.slice(rule.from, rule.to) : stringify([rule.value])
}

// One line each for what starts a rule and what it does.
export function summary(value) {
  const { nats: tn, http: th, schedule } = value.trigger || {}
  const { nats: an, http: ah, respond } = value.action || {}
  const trigger = tn ? `NATS ${tn.subject || '…'}`
    : th ? `HTTP ${th.method || '*'} ${th.path || '…'}`
      : schedule ? `Cron ${schedule.cron || '…'}` : 'No trigger yet'
  const action = an ? `NATS ${an.subject || '…'}`
    : ah ? `HTTP ${ah.method || ''} ${ah.url || '…'}`
      : respond ? 'Respond' : 'No action yet'
  return { trigger, action }
}

// A subject or path that a trigger's pattern matches, to test it with.
export const example = pattern => String(pattern ?? '').replace(/(^|[./])[*>](?=$|[./])/g, '$1test')

// Takes the «selection» marks out of a snippet.
export function readMarks(snippet) {
  const from = snippet.indexOf('«')
  if (from < 0) return { insert: snippet, from: snippet.length, to: snippet.length }
  return { insert: snippet.replace(/[«»]/g, ''), from, to: snippet.indexOf('»') - 1 }
}

// The options that can still be added to a rule, each with the change that adds
// it: { group, key, info, change: { at, insert, from, to } }.
export function optionsFor(text, rule) {
  if (!isMap(rule.node)) return []
  const { trigger, action } = rule.value
  const type = part => part && typeof part === 'object' ? Object.keys(part)[0] : undefined
  const places = [
    ['Rule', []],
    ['Trigger', type(trigger) ? ['trigger', type(trigger)] : ['trigger']],
    ['Action', type(action) ? ['action', type(action)] : ['action']],
  ]
  const out = []
  // More of what a rule can have several of.
  const addCondition = (group, key, path) => {
    const list = rule.node.getIn(path, true)
    const change = isSeq(list) && addToList(text, list, CONDITION)
    if (change) out.push({ group, key, info: 'Another one', change })
  }
  for (const [group, path] of places) {
    const map = path.length ? rule.node.getIn(path, true) : rule.node
    if (!isMap(map)) continue
    for (const field of fieldsAt(path)) {
      if (map.has(field.key) || (field.when && !field.when(rule.value))) continue
      const change = addToMap(text, map, `${field.key}:${field.insert}`)
      if (change) out.push({ group, key: field.key, info: field.info, change })
    }
    if (group === 'Rule') addCondition(group, 'condition', ['conditions', 'items'])
    if (group === 'Action') addCondition(group, 'filter condition', [...path, 'filter', 'items'])
  }
  return out
}

// Null when the block is written on one line, { like: this }, where a new line
// cannot be added.
function addToMap(text, map, snippet) {
  if (map.flow || !map.items.length) return null
  const first = map.items[0].key.range[0]
  const last = map.items.at(-1)
  return addAfter(text, last.value?.range?.[1] ?? last.key.range[1], first - lineStart(text, first), snippet)
}

function addToList(text, list, snippet) {
  if (list.flow || !list.items.length) return null
  const first = list.items[0].range[0]
  const column = text.slice(lineStart(text, first), first).indexOf('-')
  if (column < 0) return null
  return addAfter(text, list.items.at(-1).range[1], column, snippet)
}

// Adds lines below the content that ends at `end`, past a comment on that line.
function addAfter(text, end, column, snippet) {
  const contentEnd = text.slice(0, end).trimEnd().length
  const newline = text.indexOf('\n', contentEnd)
  const at = newline < 0 ? text.length : newline
  const marked = `\n${snippet}`.replace(/\n/g, `\n${' '.repeat(column)}`)
  return { at, ...readMarks(marked) }
}

// The change that appends a whole rule (or several) to a file.
export function appendRule(text, snippet) {
  const body = text.trimEnd()
  const gap = body ? '\n\n' : ''
  const { insert, from, to } = readMarks(snippet.trimEnd() + '\n')
  // With nothing to fill in, the cursor goes to the top of the new rule.
  const [start, end] = snippet.includes('«') ? [from, to] : [0, 0]
  return { at: body.length, until: text.length, insert: gap + insert, from: gap.length + start, to: gap.length + end }
}

// The change that removes a rule, with the comment right above it but not the one
// above the next rule.
export function removeRule(text, rules, index) {
  const withComment = pos => {
    while (pos > 0 && /^\s*#/.test(text.slice(lineStart(text, pos - 1), pos))) pos = lineStart(text, pos - 1)
    return pos
  }
  const next = rules[index + 1]
  return { at: withComment(rules[index].from), until: next ? withComment(next.from) : text.length, insert: '' }
}

// Where in the structure the cursor is: { path, column, siblings } for a key
// being typed, or { path, value: true } for a value after "key: ". Works from
// indentation, since the text is rarely valid YAML while someone is typing.
export function placeAt(text, pos) {
  const start = lineStart(text, pos)
  const before = text.slice(start, pos)
  const m = before.match(/^(\s*(?:- +)?)(?:(\w*)|(\w+): +["']?(\w*))$/)
  if (!m) return null

  const above = text.slice(0, start).split('\n').slice(0, -1)
  let column = m[1].length
  const path = m[3] ? [m[3]] : []
  for (let i = above.length - 1; i >= 0 && column > 0; i--) {
    const line = above[i].match(/^(\s*(?:- +)?)([\w-]+):(.*)$/)
    if (!line || line[1].length >= column) continue
    // The text of a payload, not part of the rule's structure.
    if (/^\s*[|>][+-]?\s*(#.*)?$/.test(line[3])) return null
    path.unshift(line[2])
    column = line[1].length
    // "- key:" starts the item, so its parent is left of the dash.
    if (line[1].includes('-')) column = line[1].indexOf('-') + 1
  }
  return m[3] ? { path, value: true, typed: m[4] } : { path, typed: m[2], column: m[1].length }
}
