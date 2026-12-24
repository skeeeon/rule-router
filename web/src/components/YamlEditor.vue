<script setup>
// The YAML editor: CodeMirror, plus autocomplete for the rule format and marks
// where the engine objects.
import { ref, watch, onMounted, onUnmounted } from 'vue'
import { basicSetup } from 'codemirror'
import { EditorState } from '@codemirror/state'
import { EditorView, keymap, placeholder, Decoration, MatchDecorator, ViewPlugin } from '@codemirror/view'
import { indentWithTab } from '@codemirror/commands'
import { acceptCompletion } from '@codemirror/autocomplete'
import { yaml, yamlLanguage } from '@codemirror/lang-yaml'
import { setDiagnostics } from '@codemirror/lint'
import { HighlightStyle, syntaxHighlighting } from '@codemirror/language'
import { tags } from '@lezer/highlight'
import { ruleCompletions } from '../utils/completions.js'

const props = defineProps({
  file: Object,         // { id, text }; another id shows another file
  problem: Object,      // { message, from, to } or null
  completions: Function, // () => { fields, trigger } for the rule at the cursor
})
const emit = defineEmits(['change', 'cursor'])

const host = ref(null)
let view = null
let shown = null
const states = new Map() // file id -> editor state, so each file keeps its own undo

// {variables}, also inside a payload, where YAML sees only text.
const variables = new MatchDecorator({
  regexp: /\$?\{@?[A-Za-z_][^{}\s"]*(?:\{[^{}\s"]+\}[^{}\s"]*)*\}/g,
  decoration: Decoration.mark({ class: 'cm-variable' }),
})
const variableMarks = ViewPlugin.fromClass(class {
  constructor(v) { this.decorations = variables.createDeco(v) }
  update(u) { this.decorations = variables.updateDeco(u, this.decorations) }
}, { decorations: p => p.decorations })

const colours = HighlightStyle.define([
  { tag: [tags.propertyName, tags.definition(tags.propertyName)], color: 'var(--code-key)' },
  { tag: [tags.string, tags.special(tags.string), tags.content], color: 'var(--code-text)' },
  { tag: tags.comment, color: 'var(--code-comment)', fontStyle: 'italic' },
])

const extensions = [
  // Before basicSetup, so that Tab takes a suggestion when one is open.
  keymap.of([{ key: 'Tab', run: acceptCompletion }, indentWithTab]),
  basicSetup,
  yaml(),
  yamlLanguage.data.of({ autocomplete: ruleCompletions(() => props.completions()) }),
  syntaxHighlighting(colours),
  variableMarks,
  EditorView.lineWrapping,
  placeholder('Add a rule from the menu above, or paste YAML here.'),
  EditorView.contentAttributes.of({ 'aria-label': 'Rules, as YAML', autocapitalize: 'off', autocorrect: 'off', spellcheck: 'false' }),
  EditorView.updateListener.of(u => {
    if (u.docChanged) emit('change', u.state.doc.toString())
    if (u.docChanged || u.selectionSet) emit('cursor', u.state.selection.main.head)
  }),
]

function show(file) {
  if (shown != null && shown !== file.id) states.set(shown, view.state)
  shown = file.id
  const kept = states.get(file.id)
  view.setState(kept?.doc.toString() === file.text ? kept : EditorState.create({ doc: file.text, extensions }))
  emit('cursor', view.state.selection.main.head)
}

function mark() {
  const p = props.problem
  const end = view.state.doc.length
  view.dispatch(setDiagnostics(view.state, p
    ? [{ from: Math.min(p.from, end), to: Math.min(p.to, end), severity: p.unsure ? 'info' : 'error', message: p.message }]
    : []))
}

onMounted(() => {
  view = new EditorView({ parent: host.value })
  show(props.file)
  mark()
})
onUnmounted(() => view?.destroy())

watch(() => props.file.id, () => { show(props.file); mark() })
// Text from outside the editor, such as a file that was opened again.
watch(() => props.file.text, text => { if (text !== view.state.doc.toString()) show(props.file) })
watch(() => props.problem, mark)

defineExpose({
  // Makes a change that can be undone, and selects part of what was put in.
  // change: { at, until, insert, from, to }
  apply({ at, until = at, insert, from = 0, to = from }) {
    view.dispatch({
      changes: { from: at, to: until, insert },
      selection: { anchor: at + from, head: at + to },
      userEvent: 'input',
    })
    view.dispatch({ effects: EditorView.scrollIntoView(at + from, { y: 'nearest', yMargin: 200 }) })
    view.focus()
  },
  goTo(pos, focus = true) {
    view.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: 'start', yMargin: 20 }) })
    if (focus) view.focus()
  },
})
</script>

<template>
  <div ref="host" class="yaml-editor"></div>
</template>
