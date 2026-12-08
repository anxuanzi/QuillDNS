<script setup lang="ts">
import { computed } from 'vue'

// A wordless trend line for a stat tile. It stretches to its container and
// shares the tile's story: shape only, no axes, no numbers.
const props = withDefaults(defineProps<{ values: (number | null)[], color?: string, height?: number }>(), {
  color: 'var(--qd-accent)', height: 36
})

const paths = computed(() => {
  const values = props.values.map(value => value ?? 0)
  if (values.length < 2) return null
  const max = Math.max(...values)
  if (!(max > 0)) return null
  const step = 100 / (values.length - 1)
  const points = values.map((value, index) => `${(index * step).toFixed(2)},${(31 - value / max * 28).toFixed(2)}`)
  return { line: 'M' + points.join('L'), area: 'M' + points.join('L') + 'L100,32L0,32Z' }
})
</script>

<template>
  <svg class="spark" viewBox="0 0 100 32" preserveAspectRatio="none" :style="{ height: height + 'px' }" aria-hidden="true">
    <template v-if="paths">
      <path :d="paths.area" :fill="color" class="fill" />
      <path :d="paths.line" :stroke="color" class="stroke" />
    </template>
    <line v-else x1="0" x2="100" y1="31" y2="31" class="flat" />
  </svg>
</template>

<style scoped>
.spark { display: block; width: 100%; }
.fill { fill-opacity: .1; }
.stroke { fill: none; stroke-width: 1.75; vector-effect: non-scaling-stroke; stroke-linejoin: round; stroke-linecap: round; }
.flat { stroke: var(--qd-border-strong); stroke-width: 1; vector-effect: non-scaling-stroke; }
</style>
