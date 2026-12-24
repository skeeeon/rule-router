// What is wrong with a file, if anything, and where. The answer is the engine's;
// this only turns its message into a place in the text.

import { callValidateRules } from './wasm.js'

// file: { text, rules, problems } from readRules. Returns null when the engine
// accepts the file, or { message, from, to, unsure }.
export async function checkFile({ text, rules, problems }) {
  if (!rules.length) return problems[0] ?? null
  const found = locate(await callValidateRules(text), text, rules)
  // For a YAML mistake the engine has the plainer words, and this parser the
  // better place.
  return problems.length ? { ...problems[0], message: found?.message ?? problems[0].message } : found
}

export function locate(reason, text, rules) {
  if (!reason) return null
  const start = { from: rules[0].from, to: text.length }

  // From the YAML decoder: "line 4: unknown key …", possibly several.
  const line = reason.match(/line (\d+): (.*)/)
  if (line) return { ...lineAt(text, Number(line[1])), message: line[2] }

  // From the loader: "rule 2 ("name") in this file is invalid: …", counted from 0.
  // The place says which rule, so the message need not.
  const rule = reason.match(/^rule (\d+)(?: \(".*?"\))?(?: in this file)?(?: is invalid)?:? ([^]*)/)
  if (rule && rules[rule[1]]) {
    const { from, to } = rules[rule[1]]
    const at = lineAt(text, text.slice(0, from).split('\n').length)
    // A browser has no environment, so ${VAR} was read as empty text. That is as
    // likely the cause as a mistake is.
    if (/\$\{\w+\}/.test(text.slice(from, to))) {
      return { ...at, unsure: true, message: `Not checked in full, because \${VAR} is empty in a browser: ${rule[2]}` }
    }
    return { ...at, message: rule[2] }
  }
  return { ...start, message: reason }
}

function lineAt(text, number) {
  const lines = text.split('\n')
  const line = lines[number - 1] ?? ''
  const at = lines.slice(0, number - 1).reduce((n, l) => n + l.length + 1, 0)
  const from = Math.min(at + line.search(/\S|$/), text.length)
  return { from, to: Math.min(at + line.length, text.length) }
}
