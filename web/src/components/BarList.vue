<script setup lang="ts">
import { computed } from 'vue'
import type { RouteLocationRaw } from 'vue-router'

// A ranked list where each row carries its own bar: the label and number are
// readable on their own, and the bar makes the distribution visible at a glance.
export interface BarItem {
  key: string
  label: string
  value: number
  /** Where a click takes the reader, usually the query log filtered to this row. */
  to?: RouteLocationRaw
  hint?: string
  tag?: string
  tagTone?: 'warn' | 'bad'
}

const props = withDefaults(defineProps<{
  items: BarItem[]
  format: (value: number) => string
  /** Share is shown next to the value when the total is known. */
  total?: number
  mono?: boolean
  color?: string
  emptyText?: string
}>(), { mono: true, color: 'var(--qd-accent)', emptyText: 'Nothing to show for this range' })

const max = computed(() => Math.max(1, ...props.items.map(item => item.value)))
const share = (value: number) => props.total ? (value / props.total * 100).toFixed(value / props.total < 0.1 ? 1 : 0) + '%' : ''
</script>

<template>
  <TransitionGroup v-if="items.length" name="list" tag="ol" class="bars">
    <li v-for="item in items" :key="item.key">
      <component :is="item.to ? 'RouterLink' : 'div'" :to="item.to" class="row" :title="item.hint ?? item.label">
        <span class="fill" :style="{ width: Math.max(1.5, item.value / max * 100) + '%', background: color }" />
        <span class="label" :class="{ mono }">{{ item.label }}</span>
        <span v-if="item.tag" class="qd-chip" :class="item.tagTone">{{ item.tag }}</span>
        <span class="value num">{{ format(item.value) }}</span>
        <span v-if="total" class="share num">{{ share(item.value) }}</span>
        <UIcon v-if="item.to" name="i-lucide-arrow-up-right" class="go" />
      </component>
    </li>
  </TransitionGroup>
  <div v-else class="qd-empty">{{ emptyText }}</div>
</template>

<style scoped>
.bars { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; position: relative; }
.row {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 30px;
  padding: 0 8px;
  border-radius: 6px;
  color: inherit;
  text-decoration: none;
  overflow: hidden;
  font-size: 13px;
}
.fill {
  position: absolute;
  inset: 0 auto 0 0;
  opacity: var(--qd-bar-opacity);
  border-radius: 6px;
  transition: width .5s var(--qd-ease), opacity .12s;
}
a.row:hover .fill { opacity: calc(var(--qd-bar-opacity) * 1.7); }
a.row:hover { color: var(--qd-text); }
.label { position: relative; flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--qd-text); }
.value { position: relative; font-weight: 600; color: var(--qd-text); }
.share { position: relative; width: 38px; text-align: right; color: var(--qd-muted); font-size: 12px; }
.qd-chip { position: relative; }
.go { position: relative; width: 14px; height: 14px; color: var(--qd-dim); opacity: 0; margin-left: -4px; transition: opacity .12s; }
a.row:hover .go, a.row:focus-visible .go { opacity: 1; }
</style>
