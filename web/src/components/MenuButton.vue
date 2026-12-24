<script setup>
// A button that opens a list of choices.
import { ref, nextTick, onMounted, onUnmounted } from 'vue'

defineProps({
  label: String,
  title: String,
  disabled: Boolean,
  // [{ label, info, group, run }]; a new group starts a heading
  items: { type: Array, default: () => [] },
})

const root = ref(null)
const open = ref(false)

async function toggle() {
  open.value = !open.value
  if (!open.value) return
  await nextTick()
  root.value.querySelector('.menu-item')?.focus()
}

function choose(item) {
  open.value = false
  item.run()
}

function move(event, step) {
  const all = [...root.value.querySelectorAll('.menu-item')]
  all[(all.indexOf(event.target) + step + all.length) % all.length]?.focus()
}

function close() {
  open.value = false
  root.value.querySelector('button').focus()
}

const onOutside = e => { if (!root.value?.contains(e.target)) open.value = false }
onMounted(() => document.addEventListener('pointerdown', onOutside))
onUnmounted(() => document.removeEventListener('pointerdown', onOutside))
</script>

<template>
  <div ref="root" class="menu" @keydown.esc.stop="close">
    <button class="bar-btn" :title="title" :disabled="disabled" aria-haspopup="menu" :aria-expanded="open" @click="toggle">
      {{ label }} <span class="menu-caret" aria-hidden="true">▾</span>
    </button>
    <div v-if="open" class="menu-list" role="menu">
      <template v-for="(item, i) in items" :key="i">
        <div v-if="item.group && item.group !== items[i - 1]?.group" class="menu-group">{{ item.group }}</div>
        <button
          class="menu-item"
          role="menuitem"
          @click="choose(item)"
          @keydown.down.prevent="move($event, 1)"
          @keydown.up.prevent="move($event, -1)"
        >
          <span>{{ item.label }}</span>
          <span v-if="item.info" class="menu-info">{{ item.info }}</span>
        </button>
      </template>
      <div v-if="!items.length" class="menu-group">Nothing to add here</div>
    </div>
  </div>
</template>
