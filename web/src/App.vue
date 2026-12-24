<script setup>
import { reactive, computed, ref, nextTick, onMounted, onUnmounted, watch, markRaw } from 'vue'
import { readRules, ruleAt, ruleSource, optionsFor, appendRule, removeRule } from './utils/document.js'
import { parseAndExtract } from './utils/json-fields.js'
import { checkFile } from './utils/check.js'
import { loadFiles, saveFiles } from './utils/storage.js'
import { TEMPLATES } from './utils/templates.js'
import RuleSidebar from './components/RuleSidebar.vue'
import YamlEditor from './components/YamlEditor.vue'
import RuleTester from './components/RuleTester.vue'
import MenuButton from './components/MenuButton.vue'
import KvPushModal from './components/KvPushModal.vue'
import KvPullModal from './components/KvPullModal.vue'
import HelpModal from './components/HelpModal.vue'
import ConfirmModal from './components/ConfirmModal.vue'
import Icon from './components/Icon.vue'

// The text of the open files is the only state. Everything else is read from it.
let lastId = 0
const newFile = (name, text = '') => ({ id: ++lastId, name, text, sample: '' })

const state = reactive({ files: [newFile('rules')], fileId: 1 })
const cursor = ref(0)
const editor = ref(null)
const view = ref('files') // narrow screens show one of: files | edit | test
const dialog = ref('')    // push | pull | help

const reads = new Map() // file id -> { text, …readRules(text) }
function read(file) {
  let r = reads.get(file.id)
  if (r?.text !== file.text) {
    r = markRaw({ text: file.text, ...readRules(file.text) })
    reads.set(file.id, r)
  }
  return r
}

const files = computed(() => state.files.map(f => ({ ...f, rules: read(f).rules, problem: problems[f.id] })))
const file = computed(() => state.files.find(f => f.id === state.fileId) || state.files[0])
const rules = computed(() => read(file.value).rules)
const ruleIndex = computed(() => ruleAt(rules.value, cursor.value))
const rule = computed(() => rules.value[ruleIndex.value] || null)
const source = computed(() => (rule.value ? ruleSource(file.value.text, rule.value) : ''))
const fields = computed(() => parseAndExtract(file.value.sample).fields)

// --- What the engine says about each file ---

const problems = reactive({}) // file id -> { message, from, to }, null when accepted, undefined until checked
const engineError = ref('')
const checked = new Map()
let checkTimer = null

watch(() => state.files.map(f => f.text), () => {
  clearTimeout(checkTimer)
  checkTimer = setTimeout(checkAll, 300)
}, { immediate: true })

async function checkAll() {
  for (const f of state.files) {
    const { text } = f
    if (checked.get(f.id) === text) continue
    try {
      const problem = await checkFile(read(f))
      if (f.text !== text) continue // edited meanwhile; the next check is on its way
      // An empty file has not been to the engine, so it is not accepted either.
      problems[f.id] = read(f).rules.length ? problem : problem ?? undefined
      checked.set(f.id, text)
      engineError.value = ''
    } catch (e) {
      engineError.value = `Rules cannot be checked: ${e.message}`
      return
    }
  }
}

// --- Moving around ---

const narrow = window.matchMedia('(max-width: 900px)')

async function select({ fileId, pos }) {
  state.fileId = fileId
  view.value = 'edit'
  await nextTick()
  // Without focus on a phone, where it would open the keyboard.
  if (pos !== undefined) editor.value.goTo(pos, !narrow.matches)
}

// --- Editing ---

async function edit(change) {
  view.value = 'edit'
  await nextTick()
  editor.value.apply(change)
}

const templateItems = TEMPLATES.map(t => ({ ...t, run: () => edit(appendRule(file.value.text, t.text)) }))

const optionItems = computed(() => (rule.value ? optionsFor(file.value.text, rule.value) : [])
  .map(o => ({ group: o.group, label: o.key, info: o.info, run: () => edit(o.change) })))

function setCron(cron) {
  const node = rule.value?.node.getIn?.(['trigger', 'schedule', 'cron'], true)
  if (!node?.range) return
  const insert = JSON.stringify(cron)
  edit({ at: node.range[0], until: node.range[1], insert, from: insert.length })
}

// --- Files ---

const notice = ref('')
const confirm = ref(null) // { title, message, label, run }

function unusedName(base = 'rules') {
  const used = new Set(state.files.map(f => f.name))
  let name = base
  for (let n = 2; used.has(name); n++) name = `${base}-${n}`
  return name
}

function addFile() {
  const f = newFile(unusedName())
  state.files.push(f)
  select({ fileId: f.id, pos: 0 })
}

function rename(id) {
  const f = state.files.find(x => x.id === id)
  const name = window.prompt('File name. It is also the key in a KV bucket.', f.name)?.trim().replace(/\.ya?ml$/i, '')
  if (!name || name === f.name) return
  if (state.files.some(x => x.name === name)) notice.value = `${name} is already open. Choose another name.`
  else f.name = name
}

function closeFiles(ids) {
  const run = () => {
    state.files = state.files.filter(f => !ids.includes(f.id))
    if (!state.files.length) state.files.push(newFile('rules'))
    if (!state.files.some(f => f.id === state.fileId)) state.fileId = state.files[0].id
  }
  const lost = state.files.filter(f => ids.includes(f.id) && f.text.trim())
  if (!lost.length) return run()
  confirm.value = {
    title: lost.length === 1 ? `Close ${lost[0].name}?` : `Close ${lost.length} files?`,
    message: 'Changes that you have not downloaded or pushed will be lost.',
    label: 'Close',
    run,
  }
}

// Opens files next to what is open. One with the same name is replaced, after
// asking. entries: [{ key, yaml }]
function open(entries) {
  dialog.value = ''
  const incoming = entries.map(e => ({ name: e.key, text: e.yaml.replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n') }))
  const run = () => {
    for (const { name, text } of incoming) {
      const same = state.files.find(f => f.name === name)
      if (same) same.text = text
      else state.files.push(newFile(name, text))
    }
    const names = new Set(incoming.map(f => f.name))
    state.files = state.files.filter(f => f.text.trim() || names.has(f.name))
    select({ fileId: state.files.find(f => f.name === incoming[0].name).id, pos: 0 })
  }
  const replaced = incoming
    .filter(i => state.files.some(f => f.name === i.name && f.text.trim() && f.text !== i.text))
    .map(i => i.name)
  if (!replaced.length) return run()
  confirm.value = {
    title: 'Replace open files?',
    message: `Already open here, and different: ${replaced.join(', ')}. Your version will be replaced.`,
    label: 'Replace',
    run,
  }
}

const picker = ref(null)
async function openPicked() {
  const picked = [...picker.value.files]
  picker.value.value = '' // so that choosing the same file again counts as a change
  const entries = await Promise.all(picked.map(async f => ({ key: f.name.replace(/\.ya?ml$/i, ''), yaml: await f.text() })))
  if (entries.length) open(entries)
}

function download(list) {
  for (const f of list) {
    const url = URL.createObjectURL(new Blob([f.text], { type: 'text/yaml' }))
    Object.assign(document.createElement('a'), { href: url, download: `${f.name}.yaml` }).click()
    URL.revokeObjectURL(url)
  }
}

const fileItems = computed(() => {
  const several = state.files.length > 1
  return [
    { label: 'New file', run: addFile },
    { label: 'Open from this computer…', run: () => picker.value.click() },
    { label: 'Load from KV…', run: () => { dialog.value = 'pull' } },
    { label: `Download ${file.value.name}`, info: 'Ctrl+S', group: 'Save', run: () => download([file.value]) },
    several && { label: 'Download all', group: 'Save', run: () => download(state.files) },
    { label: 'Push to KV…', group: 'Save', run: () => { dialog.value = 'push' } },
    { label: `Close ${file.value.name}`, group: 'Close', run: () => closeFiles([file.value.id]) },
    several && { label: 'Close all', group: 'Close', run: () => closeFiles(state.files.map(f => f.id)) },
  ].filter(Boolean)
})

// --- Kept between visits ---

onMounted(async () => {
  applyTheme()
  try {
    const saved = await loadFiles()
    if (saved.length) {
      state.files = saved.map(f => newFile(f.name, f.text))
      state.fileId = state.files[0].id
    }
  } catch (e) {
    notice.value = `The rules saved in this browser could not be read: ${e.message}`
  }
  watch(() => state.files.map(f => [f.name, f.text]), () => {
    try {
      saveFiles(state.files)
    } catch {
      notice.value = 'This browser has no room to keep your changes. Download the files to save them.'
    }
  }, { deep: true })
})

// --- Theme and keys ---

const THEMES = { system: 'monitor', light: 'sun', dark: 'moon' }
const theme = ref(localStorage.getItem('theme') in THEMES ? localStorage.getItem('theme') : 'system')
const prefersDark = window.matchMedia('(prefers-color-scheme: dark)')

function applyTheme() {
  document.documentElement.classList.toggle('dark', theme.value === 'dark' || (theme.value === 'system' && prefersDark.matches))
}
function cycleTheme() {
  const names = Object.keys(THEMES)
  theme.value = names[(names.indexOf(theme.value) + 1) % names.length]
  localStorage.setItem('theme', theme.value)
  applyTheme()
}

function onKeydown(e) {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
    e.preventDefault()
    download([file.value])
  } else if (e.key === '?' && !dialog.value && !e.target.closest('input, textarea, select, [contenteditable="true"]')) {
    e.preventDefault()
    dialog.value = 'help'
  }
}

onMounted(() => {
  document.addEventListener('keydown', onKeydown)
  prefersDark.addEventListener('change', applyTheme)
})
onUnmounted(() => {
  document.removeEventListener('keydown', onKeydown)
  prefersDark.removeEventListener('change', applyTheme)
  clearTimeout(checkTimer)
})
</script>

<template>
  <div class="app">
    <header class="app-header">
      <h1>Rule Builder</h1>
      <MenuButton label="File" :items="fileItems" />
      <input ref="picker" type="file" accept=".yaml,.yml" multiple hidden @change="openPicked">
      <div class="header-actions">
        <button class="icon-btn" title="Reference (?)" aria-label="Reference" @click="dialog = 'help'">?</button>
        <button class="icon-btn" :title="`Theme: ${theme}`" :aria-label="`Theme: ${theme}`" @click="cycleTheme"><Icon :name="THEMES[theme]" :size="16" /></button>
      </div>
    </header>

    <div v-if="notice || engineError" class="status error app-notice">
      <span>{{ notice || engineError }}</span>
      <button class="bar-btn" @click="notice = engineError = ''">Dismiss</button>
    </div>

    <nav class="view-tabs" aria-label="View">
      <button v-for="[id, label] in [['files', 'Files'], ['edit', 'Edit'], ['test', 'Test']]" :key="id" :class="{ active: view === id }" :aria-current="view === id" @click="view = id">{{ label }}</button>
    </nav>

    <div class="workspace" :data-view="view">
      <RuleSidebar :files="files" :file-id="file.id" :rule-index="ruleIndex" @select="select" @rename="rename" @close="closeFiles([$event])" />

      <main class="editor-pane">
        <div class="editor-bar">
          <span class="editor-file">{{ file.name }}</span>
          <MenuButton label="Add rule" title="Add a rule to this file, blank or from a template" :items="templateItems" />
          <MenuButton label="Add option" title="Add to the rule at the cursor" :items="optionItems" :disabled="!rule" />
          <button class="bar-btn" :disabled="!rule" title="Remove the rule at the cursor. Ctrl+Z brings it back" @click="edit(removeRule(file.text, rules, ruleIndex))">Remove rule</button>
        </div>
        <YamlEditor
          ref="editor"
          :file="file"
          :problem="problems[file.id]"
          :completions="() => ({ fields, trigger: rule?.value.trigger })"
          @change="file.text = $event"
          @cursor="cursor = $event"
        />
        <div class="verdict" :class="{ error: problems[file.id] && !problems[file.id].unsure, unsure: problems[file.id]?.unsure }" role="status">
          <button v-if="problems[file.id]" title="Go to the problem" @click="editor.goTo(problems[file.id].from)">{{ problems[file.id].message }}</button>
          <span v-else-if="problems[file.id] === null && rules.length">✓ The engine accepts this file</span>
          <span v-else-if="rules.length && !engineError" class="hint">Checking…</span>
        </div>
      </main>

      <RuleTester
        v-model:message="file.sample"
        :rule="rule?.value ?? null"
        :source="source"
        :rule-key="`${file.id}/${ruleIndex}`"
        @set-cron="setCron"
      />
    </div>

    <KvPushModal v-if="dialog === 'push'" :files="files" :file-id="file.id" @close="dialog = ''" />
    <KvPullModal v-if="dialog === 'pull'" @close="dialog = ''" @load="open" />
    <HelpModal v-if="dialog === 'help'" @close="dialog = ''" />
    <ConfirmModal
      v-if="confirm"
      :title="confirm.title"
      :message="confirm.message"
      :confirm-label="confirm.label"
      :danger="true"
      @confirm="confirm.run(); confirm = null"
      @close="confirm = null"
    />
  </div>
</template>
