<script setup lang="ts">
import { computed } from 'vue'
import { useTween } from '../lib/tween'
import Sparkline from './Sparkline.vue'

// The headline tile: one number, how it moved against the previous window,
// and the shape of the trend behind it.
const props = withDefaults(defineProps<{
  label: string
  value: number
  format: (value: number) => string
  /** Change against the previous window, already formatted (e.g. "+12.4%"). */
  delta?: string
  /** Direction of the change; decides the arrow. */
  direction?: 'up' | 'down' | 'flat'
  /** Whether that direction is good news, bad news, or just news. */
  tone?: 'good' | 'bad' | 'neutral'
  compare?: string
  spark?: (number | null)[]
  sparkColor?: string
  loading?: boolean
  index?: number
}>(), { direction: 'flat', tone: 'neutral', index: 0 })

const shown = useTween(() => props.value)
const text = computed(() => props.format(shown.value))
const arrow = computed(() => props.direction === 'up' ? 'i-lucide-arrow-up-right' : props.direction === 'down' ? 'i-lucide-arrow-down-right' : 'i-lucide-minus')
</script>

<template>
  <section class="qd-card stat qd-rise" :style="{ '--i': index }">
    <header>
      <span class="qd-label">{{ label }}</span>
      <span v-if="delta && !loading" class="delta" :class="tone" :title="compare">
        <UIcon :name="arrow" />{{ delta }}
      </span>
    </header>
    <div v-if="loading" class="qd-skeleton value-skeleton" />
    <div v-else class="value">{{ text }}</div>
    <div class="sub"><slot /></div>
    <Sparkline v-if="spark" class="spark" :values="spark" :color="sparkColor" />
  </section>
</template>

<style scoped>
.stat { padding: 14px 16px 0; overflow: hidden; min-height: 148px; }
header { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: 22px; }
.value {
  margin-top: 6px;
  font-size: 28px;
  line-height: 1.15;
  font-weight: 650;
  letter-spacing: -.025em;
  color: var(--qd-text);
  white-space: nowrap;
}
.value-skeleton { height: 30px; width: 55%; margin-top: 8px; }
.sub { margin-top: 3px; min-height: 18px; font-size: 12px; color: var(--qd-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.spark { margin: auto -16px 0; width: calc(100% + 32px); padding-top: 8px; }
.delta {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  height: 22px;
  padding: 0 7px 0 5px;
  border-radius: 99px;
  font-size: 12px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  background: var(--qd-hover);
  color: var(--qd-muted);
  white-space: nowrap;
}
.delta.good { background: var(--qd-good-soft); color: var(--qd-good); }
.delta.bad { background: var(--qd-bad-soft); color: var(--qd-bad); }
@media (max-width: 720px) {
  .stat { min-height: 132px; padding: 12px 12px 0; }
  .value { font-size: 23px; }
  .spark { margin: auto -12px 0; width: calc(100% + 24px); }
}
</style>
