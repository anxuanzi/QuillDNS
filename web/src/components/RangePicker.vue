<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RANGES, isRange } from '../lib/ranges'
import { formatDateTime } from '../lib/format'

// The time range for the page. Presets are relative ("last 24 hours") and
// keep moving with the clock; pages that can show history also accept an
// absolute from/to pair. Both forms live in the URL.
const range = defineModel<string>({ required: true })
const from = defineModel<string>('from', { default: '' })
const to = defineModel<string>('to', { default: '' })
const props = defineProps<{ custom?: boolean }>()

const isCustom = computed(() => props.custom && from.value !== '')
const open = ref(false)

// <input type="datetime-local"> speaks local wall time without a zone.
const local = (iso: string) => {
  if (!iso) return ''
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return ''
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
const draftFrom = ref(local(from.value))
const draftTo = ref(local(to.value))
watch(open, value => {
  if (!value) return
  draftFrom.value = local(from.value) || local(new Date(Date.now() - 3600_000).toISOString())
  draftTo.value = local(to.value) || local(new Date().toISOString())
})
const draftError = computed(() => {
  if (!draftFrom.value) return 'Choose a start time'
  if (draftTo.value && new Date(draftTo.value) <= new Date(draftFrom.value)) return 'The end must be after the start'
  return ''
})

function pick(value: string) {
  from.value = ''
  to.value = ''
  range.value = value
}
function apply() {
  if (draftError.value) return
  from.value = new Date(draftFrom.value).toISOString()
  to.value = draftTo.value ? new Date(draftTo.value).toISOString() : ''
  open.value = false
}

const selectItems = computed(() => [
  ...RANGES.map(preset => ({ label: preset.label, value: preset.value })),
  ...(isCustom.value ? [{ label: 'Custom range', value: 'custom' }] : [])
])
const selected = computed({
  get: () => isCustom.value ? 'custom' : isRange(range.value) ? range.value : '24h',
  set: value => { if (value !== 'custom') pick(value) }
})
const customLabel = computed(() => isCustom.value
  ? formatDateTime(from.value) + ' → ' + (to.value ? formatDateTime(to.value) : 'now')
  : 'Custom range')
</script>

<template>
  <div class="range">
    <div class="presets" role="group" aria-label="Time range">
      <button
        v-for="preset in RANGES" :key="preset.value" type="button" class="preset"
        :class="{ on: !isCustom && range === preset.value }" :aria-pressed="!isCustom && range === preset.value"
        :title="preset.label" @click="pick(preset.value)"
      >{{ preset.short }}</button>
    </div>
    <div class="compact"><USelect v-model="selected" :items="selectItems" size="sm" aria-label="Time range" /></div>
    <UPopover v-if="custom" v-model:open="open" :content="{ align: 'end' }">
      <UTooltip :text="customLabel">
        <UButton
          icon="i-lucide-calendar-range" size="sm" :color="isCustom ? 'primary' : 'neutral'"
          :variant="isCustom ? 'soft' : 'outline'" aria-label="Custom time range"
        />
      </UTooltip>
      <template #content>
        <form class="custom" @submit.prevent="apply">
          <div class="qd-label">Custom range</div>
          <UFormField label="From"><UInput v-model="draftFrom" type="datetime-local" class="w-full" /></UFormField>
          <UFormField label="To" help="Leave empty to follow the present."><UInput v-model="draftTo" type="datetime-local" class="w-full" /></UFormField>
          <p v-if="draftError" class="error">{{ draftError }}</p>
          <div class="actions">
            <UButton v-if="isCustom" type="button" color="neutral" variant="ghost" size="sm" @click="pick(range); open = false">Clear</UButton>
            <UButton type="submit" size="sm" :disabled="!!draftError">Apply range</UButton>
          </div>
        </form>
      </template>
    </UPopover>
  </div>
</template>

<style scoped>
.range { display: flex; align-items: center; gap: 6px; }
.presets { display: flex; padding: 2px; border-radius: 8px; background: var(--qd-hover); border: 1px solid var(--qd-border); }
.preset {
  all: unset;
  cursor: pointer;
  min-width: 30px;
  padding: 0 8px;
  height: 26px;
  line-height: 26px;
  text-align: center;
  border-radius: 6px;
  font-size: 12px;
  font-weight: 600;
  color: var(--qd-muted);
  transition: background-color .15s, color .15s, box-shadow .15s;
}
.preset:hover { color: var(--qd-text); }
.preset:focus-visible { outline: 2px solid var(--qd-accent); }
.preset.on { background: var(--qd-panel); color: var(--qd-text); box-shadow: 0 1px 2px rgba(15, 31, 51, .12); }
.compact { display: none; }
.custom { display: flex; flex-direction: column; gap: 10px; padding: 14px; width: 264px; }
.error { margin: 0; font-size: 12px; color: var(--qd-bad); }
.actions { display: flex; justify-content: flex-end; gap: 6px; }
@media (max-width: 900px) {
  .presets { display: none; }
  .compact { display: block; }
}
</style>
