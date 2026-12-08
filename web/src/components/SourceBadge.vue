<script setup lang="ts">
// Where an answer came from. The dot carries the same colour the charts use
// for that source; the word stays in text ink.
const props = defineProps<{ source: string }>()
const labels: Record<string, string> = { local: 'Local', cache: 'Cache', upstream: 'Upstream', error: 'Error' }
const colors: Record<string, string> = {
  local: 'var(--qd-local)', cache: 'var(--qd-cache)', upstream: 'var(--qd-upstream)', error: 'var(--qd-bad-mark)'
}
</script>

<template>
  <span class="source">
    <span class="dot" :style="{ background: colors[props.source] ?? 'var(--qd-dim)' }" />{{ labels[props.source] ?? props.source }}
  </span>
</template>

<style scoped>
.source { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: var(--qd-text-2); white-space: nowrap; }
.dot { width: 8px; height: 8px; border-radius: 99px; flex: none; }
</style>
