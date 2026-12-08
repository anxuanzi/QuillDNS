<script setup lang="ts">
import { ref } from 'vue'
import { copyText } from '../lib/format'

const props = defineProps<{ text: string, label?: string }>()
const copied = ref(false)
async function copy() {
  if (!(await copyText(props.text))) return
  copied.value = true
  setTimeout(() => { copied.value = false }, 1200)
}
</script>

<template>
  <button type="button" class="copy" :class="{ copied }" :aria-label="label ?? 'Copy ' + text" :title="copied ? 'Copied' : (label ?? 'Copy')" @click.stop.prevent="copy">
    <UIcon :name="copied ? 'i-lucide-check' : 'i-lucide-copy'" />
  </button>
</template>

<style scoped>
.copy {
  all: unset;
  display: inline-grid;
  place-items: center;
  width: 22px;
  height: 22px;
  border-radius: 5px;
  color: var(--qd-dim);
  cursor: pointer;
  flex: none;
  transition: color .12s, background-color .12s;
}
.copy:hover { color: var(--qd-text); background: var(--qd-active); }
.copy:focus-visible { outline: 2px solid var(--qd-accent); }
.copy.copied { color: var(--qd-good); }
.copy :deep(svg), .copy span { width: 13px; height: 13px; }
</style>
