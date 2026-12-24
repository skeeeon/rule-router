<script setup>
import { reactive, ref, computed, onMounted, onUnmounted } from 'vue'
import { pushFiles, testConnection } from '../utils/nats.js'
import { callValidateRules } from '../utils/wasm.js'

const props = defineProps({
  files: Array,     // [{ id, name, text, rules }]
  fileId: Number,   // the file in the editor, chosen to begin with
})
const emit = defineEmits(['close'])

const selected = ref(new Set([props.fileId]))
const chosen = computed(() => props.files.filter(f => selected.value.has(f.id)))

function toggle(id) {
  if (!selected.value.delete(id)) selected.value.add(id)
}

const form = reactive({
  url: 'ws://localhost:9222',
  bucket: 'rules',
  creds: null,
})

const status = ref('')
const statusType = ref('')
const loading = ref(false)

function onEscape(e) { if (e.key === 'Escape') emit('close') }

onMounted(() => {
  document.addEventListener('keydown', onEscape)
  form.url = sessionStorage.getItem('kv.url') || 'ws://localhost:9222'
  form.bucket = sessionStorage.getItem('kv.bucket') || 'rules'
})

onUnmounted(() => { document.removeEventListener('keydown', onEscape) })

function saveSettings() {
  sessionStorage.setItem('kv.url', form.url)
  sessionStorage.setItem('kv.bucket', form.bucket)
}

async function onCredsFile(event) {
  const file = event.target.files[0]
  if (!file) return
  form.creds = await file.text()
}

async function test() {
  loading.value = true
  status.value = ''
  try {
    await testConnection({ url: form.url, creds: form.creds })
    status.value = 'Connection successful'
    statusType.value = 'success'
  } catch (err) {
    status.value = `Connection failed: ${err.message}`
    statusType.value = 'error'
  } finally {
    loading.value = false
  }
}

async function push() {
  saveSettings()
  loading.value = true
  status.value = ''

  try {
    // Refuse what the router would refuse, before anything is written.
    for (const f of chosen.value) {
      if (!f.text.trim()) throw new Error(`${f.name} is empty`)
      const reason = await callValidateRules(f.text, true)
      if (reason) throw new Error(`${f.name}: ${reason}`)
    }
    await pushFiles({ url: form.url, creds: form.creds, bucket: form.bucket, files: chosen.value })
    status.value = `Pushed to ${form.bucket}: ${chosen.value.map(f => f.name).join(', ')}`
    statusType.value = 'success'
  } catch (err) {
    status.value = `Push failed: ${err.message}`
    statusType.value = 'error'
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="modal-overlay" @click.self="emit('close')">
    <div class="modal">
      <div class="modal-header">
        <h2>Push to NATS KV</h2>
        <button class="remove-btn" @click="emit('close')">&times;</button>
      </div>

      <div class="modal-body">
        <div class="field">
          <label>NATS URL</label>
          <input v-model="form.url" placeholder="ws://localhost:9222">
        </div>
        <div class="field">
          <label>Credentials File <span class="optional">(.creds)</span></label>
          <input type="file" accept=".creds" @change="onCredsFile">
        </div>
        <div class="field">
          <label>Bucket</label>
          <input v-model="form.bucket" placeholder="rules">
        </div>

        <div class="kv-key-list">
          <label v-for="f in files" :key="f.id" class="kv-key-item" :class="{ selected: selected.has(f.id) }">
            <input type="checkbox" :checked="selected.has(f.id)" @change="toggle(f.id)">
            <span class="kv-key-name">{{ f.name }}</span>
            <span class="kv-key-size">{{ f.rules.length }} rule{{ f.rules.length === 1 ? '' : 's' }}</span>
          </label>
        </div>
        <p class="field-hint">The file name is the key. A key that already exists is replaced.</p>

        <div v-if="status" class="status" :class="statusType">{{ status }}</div>
      </div>

      <div class="modal-footer">
        <button @click="test" :disabled="loading">Test Connection</button>
        <button @click="push" :disabled="loading || !chosen.length" class="primary-btn">
          {{ loading ? 'Pushing…' : `Push ${chosen.length} File${chosen.length === 1 ? '' : 's'}` }}
        </button>
      </div>
    </div>
  </div>
</template>
