<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { REFRESH_CHOICES, lastRefreshed, refreshNow, refreshSeconds, refreshing } from '../lib/live'
import { formatClock } from '../lib/format'

// Manual refresh plus the auto-refresh interval, shared by every page.
const items = computed(() => [[
  { label: 'Auto-refresh', type: 'label' as const },
  ...REFRESH_CHOICES.map(choice => ({
    label: choice.value ? 'Every ' + choice.label : 'Off',
    type: 'checkbox' as const,
    checked: refreshSeconds.value === choice.value,
    onUpdateChecked: () => { refreshSeconds.value = choice.value },
    onSelect: (event: Event) => { event.preventDefault(); refreshSeconds.value = choice.value }
  }))
]])
const current = computed(() => REFRESH_CHOICES.find(choice => choice.value === refreshSeconds.value)?.label ?? 'Off')

// The spinner is held for a beat so a 5 ms refresh still registers as one.
const spinning = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined
function refresh() {
  refreshNow()
  spinning.value = true
  clearTimeout(timer)
  timer = setTimeout(() => { spinning.value = false }, 600)
}
const tick = ref(0)
let clock: ReturnType<typeof setInterval>
onMounted(() => { clock = setInterval(() => tick.value++, 1000) })
onUnmounted(() => { clearInterval(clock); clearTimeout(timer) })
const updated = computed(() => { void tick.value; return lastRefreshed.value ? 'Updated ' + formatClock(lastRefreshed.value) : 'Refresh' })
</script>

<template>
  <div class="refresh">
    <UTooltip :text="updated">
      <button type="button" class="now" aria-label="Refresh now" @click="refresh">
        <UIcon name="i-lucide-refresh-cw" :class="{ 'qd-spin': spinning || refreshing }" />
      </button>
    </UTooltip>
    <UDropdownMenu :items="items" :content="{ align: 'end' }">
      <button type="button" class="every" :aria-label="'Auto-refresh: ' + current">
        <span v-if="refreshSeconds" class="live" />{{ current }}<UIcon name="i-lucide-chevron-down" class="chev" />
      </button>
    </UDropdownMenu>
  </div>
</template>

<style scoped>
.refresh { display: flex; align-items: stretch; height: 32px; border: 1px solid var(--qd-border); border-radius: 8px; background: var(--qd-panel); }
button {
  all: unset;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  color: var(--qd-text-2);
  font-size: 12px;
  font-weight: 600;
  transition: background-color .12s, color .12s;
}
button:hover { background: var(--qd-hover); color: var(--qd-text); }
button:focus-visible { outline: 2px solid var(--qd-accent); outline-offset: -1px; }
.now { padding: 0 9px; border-radius: 7px 0 0 7px; border-right: 1px solid var(--qd-border); }
.every { padding: 0 7px 0 9px; border-radius: 0 7px 7px 0; font-variant-numeric: tabular-nums; }
.chev { width: 13px; height: 13px; color: var(--qd-dim); }
.live { width: 7px; height: 7px; border-radius: 99px; background: var(--qd-good); color: var(--qd-good); animation: qd-pulse 2s infinite; }
@media (max-width: 520px) {
  .every { display: none; }
  .now { border-right: 0; border-radius: 7px; }
}
</style>
