<script setup lang="ts">
import { computed } from 'vue'

// A part-to-whole bar: each segment's width is its share of the total. The
// accompanying legend (rendered by the caller) carries names and numbers, so
// the bar never relies on colour alone.
export interface Segment { key: string, label: string, value: number, color: string }
const props = defineProps<{ segments: Segment[], format: (value: number) => string }>()
const total = computed(() => props.segments.reduce((sum, segment) => sum + segment.value, 0))
</script>

<template>
  <div class="segments" role="img" :aria-label="segments.map(s => s.label + ' ' + format(s.value)).join(', ')">
    <template v-if="total > 0">
      <div
        v-for="segment in segments.filter(s => s.value > 0)" :key="segment.key" class="segment"
        :style="{ flexGrow: segment.value, background: segment.color }"
        :title="segment.label + ': ' + format(segment.value) + ' (' + (segment.value / total * 100).toFixed(1) + '%)'"
      />
    </template>
    <div v-else class="segment none" />
  </div>
</template>

<style scoped>
.segments { display: flex; gap: 2px; height: 24px; }
.segment { flex-basis: 0; min-width: 3px; transition: flex-grow .5s var(--qd-ease); }
.segment:first-child { border-radius: 5px 0 0 5px; }
.segment:last-child { border-radius: 0 5px 5px 0; }
.segment:only-child { border-radius: 5px; }
.segment.none { flex-grow: 1; background: var(--qd-hover); }
</style>
