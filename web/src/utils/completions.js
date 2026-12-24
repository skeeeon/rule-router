// Autocomplete for the YAML editor: keys and fixed values from the schema, and
// {variables} from the sample message and the rule's trigger.

import { fieldsAt } from './schema.js'
import { placeAt, readMarks } from './document.js'
import { buildContextVars } from './context-vars.js'

// context() returns { fields, trigger } for the rule being edited.
export function ruleCompletions(context) {
  return (cc) => {
    const text = cc.state.doc.toString()

    // Inside {…}. A bare "{" is as likely to open JSON, so wait for a letter.
    const variable = cc.matchBefore(/\{[@\w][^{}\s"]*/)
    if (variable) return variables(variable, text, context())

    const place = placeAt(text, cc.pos)
    if (!place || (!place.typed && !cc.explicit)) return null
    const from = cc.pos - place.typed.length

    if (place.value) {
      const field = fieldsAt(place.path.slice(0, -1)).find(f => f.key === place.path.at(-1))
      if (!field?.values) return null
      return { from, options: field.values.map(label => ({ label, type: 'enum' })) }
    }
    const indent = '\n' + ' '.repeat(place.column)
    return {
      from,
      options: fieldsAt(place.path).map(f => ({
        label: f.key,
        detail: f.info,
        type: 'property',
        apply: (view, _, a, b) => {
          const s = readMarks(`${f.key}:${f.insert}`.replace(/\n/g, indent))
          view.dispatch({ changes: { from: a, to: b, insert: s.insert }, selection: { anchor: a + s.from, head: a + s.to }, userEvent: 'input.complete' })
        },
      })),
    }
  }
}

function variables(match, text, { fields, trigger }) {
  const all = [
    ...fields.filter(f => f.type !== 'object').map(f => ({ ...f, category: 'message' })),
    ...buildContextVars(trigger),
  ]
  return {
    from: match.from + 1,
    options: all.map(v => ({
      label: v.path,
      detail: `${v.category}: ${v.sample}`,
      type: 'variable',
      boost: v.category === 'message' ? 1 : 0,
      apply: (view, _, a, b) => {
        // A name ending in "." still needs the rest, so leave it open.
        const close = v.path.endsWith('.') || view.state.sliceDoc(b, b + 1) === '}' ? '' : '}'
        const end = a + v.path.length + (v.path.endsWith('.') ? 0 : 1)
        view.dispatch({ changes: { from: a, to: b, insert: v.path + close }, selection: { anchor: end }, userEvent: 'input.complete' })
      },
    })),
  }
}
