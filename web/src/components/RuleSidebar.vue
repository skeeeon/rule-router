<script setup>
import { ref, computed } from 'vue'
import { summary } from '../utils/document.js'
import Icon from './Icon.vue'

const props = defineProps({
  files: Array,       // [{ id, name, rules, problem }]
  fileId: Number,     // the file in the editor
  ruleIndex: Number,  // the rule at the cursor
})
const emit = defineEmits(['select', 'rename', 'close'])

const search = ref('')

const shown = computed(() => {
  const q = search.value.trim().toLowerCase()
  return props.files
    .map(f => ({
      ...f,
      rules: f.rules
        .map((r, index) => ({ index, name: r.value.name, from: r.from, to: r.to, ...summary(r.value) }))
        .filter(r => !q || [f.name, r.name, r.trigger, r.action].join('\n').toLowerCase().includes(q)),
    }))
    .filter(f => !q || f.rules.length || f.name.toLowerCase().includes(q))
})

const hasProblem = (file, rule) => file.problem && !file.problem.unsure && file.problem.from >= rule.from && file.problem.from < rule.to
</script>

<template>
  <aside class="rule-sidebar">
    <div class="sidebar-header">
      <input v-model="search" class="sidebar-search" type="search" placeholder="Search rules…" aria-label="Search rules" autocomplete="off" spellcheck="false">
    </div>

    <div class="sidebar-tree">
      <div v-for="file in shown" :key="file.id" class="sidebar-file">
        <div class="sidebar-file-header" :class="{ active: file.id === fileId }">
          <button class="file-toggle" @click="emit('select', { fileId: file.id })">
            <span class="file-name">{{ file.name }}</span>
            <span v-if="file.problem && !file.problem.unsure" class="sr-error" title="The engine does not accept this file"><Icon name="alert" :size="12" /></span>
          </button>
          <button class="file-btn" title="Rename file" aria-label="Rename file" @click="emit('rename', file.id)"><Icon name="pencil" /></button>
          <button class="file-btn" title="Close file" aria-label="Close file" @click="emit('close', file.id)">×</button>
        </div>

        <button
          v-for="rule in file.rules"
          :key="rule.index"
          class="sidebar-rule"
          :class="{ active: file.id === fileId && rule.index === ruleIndex, 'has-errors': hasProblem(file, rule) }"
          @click="emit('select', { fileId: file.id, pos: rule.from })"
        >
          <span v-if="rule.name" class="sr-name">{{ rule.name }}</span>
          <span class="sr-line">{{ rule.trigger }}</span>
          <span class="sr-line">→ {{ rule.action }}</span>
        </button>
      </div>
      <p v-if="!shown.length" class="sidebar-empty">No rules match “{{ search }}”.</p>
    </div>
  </aside>
</template>
