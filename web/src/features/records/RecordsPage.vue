<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch, watchEffect } from 'vue'
import { useRouter } from 'vue-router'
import { useQuery, useQueryCache } from '@pinia/colada'
import { defineShortcuts, useToast } from '@nuxt/ui/composables'
import { RECORD_TYPES, api, errorMessage, recordInput, type DNSRecord, type RecordInput } from '../../lib/api'
import { buildTargets, buildTree, compareNames, compareTypes, compareValues, download, exportRecords, rdata, trim, zoneOf, type TreeGroup, type TreeRow } from '../../lib/dns'
import { bottomBarOpen, confirm } from '../../lib/confirm'
import { copyText, formatAgo, formatCount, formatInt, formatTTL } from '../../lib/format'
import { useAutoRefresh } from '../../lib/live'
import { patchQuery, useDebouncedParam, useQueryList, useQueryParam } from '../../lib/query-state'
import { useRecords } from '../../lib/shared'
import CopyButton from '../../components/CopyButton.vue'
import MiniSwitch from '../../components/MiniSwitch.vue'
import TypeBadge from '../../components/TypeBadge.vue'
import ImportDialog from './ImportDialog.vue'
import RecordEditor from './RecordEditor.vue'

const router = useRouter()
const toast = useToast()
const cache = useQueryCache()

// ---- View state, all of it in the URL ---------------------------------------

const q = useQueryParam('q')
const search = useDebouncedParam(q, 180)
const types = useQueryList('type')
const status = useQueryParam('status', 'all')
const group = useQueryParam('group', 'zone')
const sort = useQueryParam('sort', 'name')
const dir = useQueryParam('dir', 'asc')
const usageWindow = useQueryParam('usage', '24h')
const newParam = useQueryParam('new')
const editParam = useQueryParam('edit')
const importParam = useQueryParam('import')
const nameParam = useQueryParam('name')

const { data: recordData, refetch: refetchRecords, error: recordsError, isPending } = useRecords()
const usageQuery = useQuery({
  key: () => ['record-usage', usageWindow.value],
  query: () => api.recordUsage(usageWindow.value),
  placeholderData: previous => previous
})
useAutoRefresh(() => Promise.all([refetchRecords(), usageQuery.refetch()]))

const records = computed(() => recordData.value?.data ?? [])
const usage = computed(() => usageQuery.data.value?.data ?? {})
const hits = (record: DNSRecord) => usage.value[record.name]?.count ?? 0

const COLUMNS: { key: string, label: string, right?: boolean }[] = [
  { key: 'name', label: 'Name' }, { key: 'type', label: 'Type' }, { key: 'value', label: 'Value' },
  { key: 'ttl', label: 'TTL', right: true }, { key: 'queries', label: 'Queries', right: true }
]
const STATUSES = [
  { label: 'Any status', value: 'all' },
  { label: 'Enabled', value: 'enabled' },
  { label: 'Disabled', value: 'disabled' },
  { label: 'Unused', value: 'unused' }
]
const GROUPS = [
  { value: 'zone', label: 'Zones', icon: 'i-lucide-list-tree', hint: 'Group by zone and sub-domain' },
  { value: 'target', label: 'Targets', icon: 'i-lucide-crosshair', hint: 'Group by what records point at' },
  { value: 'flat', label: 'Flat', icon: 'i-lucide-rows-3', hint: 'One sortable list' }
]
const USAGE_WINDOWS = [{ label: 'Last 24 hours', value: '24h' }, { label: 'Last 7 days', value: '7d' }, { label: 'Last 30 days', value: '30d' }]
const typeItems = computed(() => RECORD_TYPES.map(type => ({ label: type, value: type, count: records.value.filter(record => record.type === type).length }))
  .filter(item => item.count || types.value.includes(item.value)))

const filtered = computed(() => {
  const tokens = q.value.toLowerCase().split(/\s+/).filter(Boolean)
  return records.value.filter(record => {
    if (types.value.length && !types.value.includes(record.type)) return false
    if (status.value === 'enabled' && !record.enabled) return false
    if (status.value === 'disabled' && record.enabled) return false
    if (status.value === 'unused' && (!record.enabled || hits(record) > 0)) return false
    if (!tokens.length) return true
    const haystack = (record.name + ' ' + record.value + ' ' + record.type + ' ' + (record.note ?? '')).toLowerCase()
    return tokens.every(token => haystack.includes(token))
  })
})
const filtering = computed(() => q.value !== '' || types.value.length > 0 || status.value !== 'all')
function clearFilters() {
  search.value = ''
  patchQuery(router, { q: undefined, type: undefined, status: undefined })
}

// ---- Grouping -----------------------------------------------------------------

const collapsedKey = 'quilldns:records-collapsed'
const collapsed = ref(new Set<string>())
try { collapsed.value = new Set(JSON.parse(window.localStorage.getItem(collapsedKey) ?? '[]')) } catch { /* start expanded */ }
watch(collapsed, value => {
  try { window.localStorage.setItem(collapsedKey, JSON.stringify([...value])) } catch { /* session only */ }
})
function toggleGroup(key: string) {
  const next = new Set(collapsed.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  collapsed.value = next
}
// A search must never hide its own matches inside a collapsed group.
const effectiveCollapsed = computed(() => q.value ? new Set<string>() : collapsed.value)

const sorters: Record<string, (a: DNSRecord, b: DNSRecord) => number> = {
  name: (a, b) => compareNames(a.name, b.name) || compareTypes(a.type, b.type),
  type: (a, b) => compareTypes(a.type, b.type) || compareNames(a.name, b.name),
  value: (a, b) => compareValues(a.value, b.value) || compareNames(a.name, b.name),
  ttl: (a, b) => a.ttl - b.ttl || compareNames(a.name, b.name),
  queries: (a, b) => hits(a) - hits(b) || compareNames(a.name, b.name),
  updated: (a, b) => (a.updated_at ?? '').localeCompare(b.updated_at ?? '') || compareNames(a.name, b.name)
}
const rows = computed<TreeRow[]>(() => {
  if (group.value === 'target') return buildTargets(filtered.value, effectiveCollapsed.value)
  if (group.value === 'flat') {
    const sorter = sorters[sort.value] ?? sorters.name
    const sign = dir.value === 'desc' ? -1 : 1
    return [...filtered.value].sort((a, b) => sign * sorter(a, b))
      .map(record => ({ kind: 'record', key: record.id, record, depth: 0, head: trim(record.name), tail: '' }))
  }
  return buildTree(filtered.value, effectiveCollapsed.value)
})
const groupKeys = computed(() => {
  // Every group that exists when nothing is collapsed.
  const all = group.value === 'target' ? buildTargets(filtered.value, new Set()) : group.value === 'zone' ? buildTree(filtered.value, new Set()) : []
  return all.filter(row => row.kind === 'group').map(row => row.key)
})
const allCollapsed = computed(() => groupKeys.value.length > 0 && groupKeys.value.filter(key => key.startsWith('z:') || key.startsWith('t:')).every(key => collapsed.value.has(key)))
function toggleAll() {
  collapsed.value = allCollapsed.value ? new Set() : new Set(groupKeys.value)
}
function setSort(column: string) {
  if (group.value !== 'flat') return
  if (sort.value === column) dir.value = dir.value === 'asc' ? 'desc' : 'asc'
  else { sort.value = column; dir.value = column === 'queries' || column === 'updated' ? 'desc' : 'asc' }
}
const groupHits = (row: TreeGroup) => {
  let total = 0
  for (const name of new Set(row.records.map(record => record.name))) total += usage.value[name]?.count ?? 0
  return total
}
const groupTypes = (row: TreeGroup) => {
  const counts = new Map<string, number>()
  for (const record of row.records) counts.set(record.type, (counts.get(record.type) ?? 0) + 1)
  return [...counts.entries()].sort((a, b) => compareTypes(a[0], b[0])).map(([type, count]) => count + ' ' + type).join(' · ')
}

const stats = computed(() => ({
  total: records.value.length,
  zones: new Set(records.value.map(record => zoneOf(record.name))).size,
  disabled: records.value.filter(record => !record.enabled).length,
  unused: records.value.filter(record => record.enabled && hits(record) === 0).length
}))

// ---- Selection and bulk actions -------------------------------------------------

const selected = ref(new Set<string>())
watchEffect(() => { bottomBarOpen.value = selected.value.size > 0 })
onUnmounted(() => { bottomBarOpen.value = false })
watch(records, list => {
  const ids = new Set(list.map(record => record.id))
  const kept = [...selected.value].filter(id => ids.has(id))
  if (kept.length !== selected.value.size) selected.value = new Set(kept)
})
const selection = computed(() => records.value.filter(record => selected.value.has(record.id)))
function setSelected(list: DNSRecord[], on: boolean) {
  const next = new Set(selected.value)
  for (const record of list) on ? next.add(record.id) : next.delete(record.id)
  selected.value = next
}
const checkState = (list: DNSRecord[]) => {
  const count = list.filter(record => selected.value.has(record.id)).length
  return { checked: count > 0 && count === list.length, indeterminate: count > 0 && count < list.length }
}
const headState = computed(() => checkState(filtered.value))

const busy = ref(false)
async function batch(update: DNSRecord[], done: string) {
  if (!update.length || busy.value) return false
  busy.value = true
  try {
    await api.batchRecords({ update: update.map(record => ({ ...recordInput(record), id: record.id })) })
    await cache.invalidateQueries({ key: ['records'] })
    toast.add({ title: done, icon: 'i-lucide-circle-check', color: 'success' })
    return true
  } catch (error) {
    toast.add({ title: 'Nothing was changed', description: errorMessage(error), icon: 'i-lucide-circle-x', color: 'error', duration: 9000 })
    return false
  } finally {
    busy.value = false
  }
}
const plural = (count: number) => count + ' record' + (count === 1 ? '' : 's')
async function bulkEnable(enabled: boolean) {
  const targets = selection.value.filter(record => record.enabled !== enabled)
  if (!targets.length) return
  await batch(targets.map(record => ({ ...record, enabled })), (enabled ? 'Enabled ' : 'Disabled ') + plural(targets.length))
}
async function bulkDelete() {
  const targets = selection.value
  const ok = await confirm({
    title: 'Delete ' + plural(targets.length) + '?',
    description: targets.slice(0, 4).map(record => trim(record.name)).join(', ') + (targets.length > 4 ? ' and ' + (targets.length - 4) + ' more' : '') +
      ' will stop being answered locally. This cannot be undone.',
    confirmLabel: 'Delete ' + plural(targets.length), danger: true
  })
  if (!ok || busy.value) return
  busy.value = true
  try {
    await api.batchRecords({ delete: targets.map(record => record.id) })
    await cache.invalidateQueries({ key: ['records'] })
    selected.value = new Set()
    toast.add({ title: 'Deleted ' + plural(targets.length), icon: 'i-lucide-trash-2', color: 'neutral' })
  } catch (error) {
    toast.add({ title: 'Nothing was deleted', description: errorMessage(error), icon: 'i-lucide-circle-x', color: 'error' })
  } finally {
    busy.value = false
  }
}

const bulkDialog = ref<'ttl' | 'value' | null>(null)
const bulkTTL = ref(300)
const bulkValue = ref('')
const retargetable = computed(() => selection.value.filter(record => ['A', 'AAAA', 'CNAME', 'PTR'].includes(record.type)))
function openBulk(kind: 'ttl' | 'value') {
  bulkTTL.value = selection.value[0]?.ttl ?? 300
  const values = new Set(retargetable.value.map(record => record.value))
  bulkValue.value = values.size === 1 ? trim([...values][0]) : ''
  bulkDialog.value = kind
}
async function applyBulk() {
  const ok = bulkDialog.value === 'ttl'
    ? await batch(selection.value.map(record => ({ ...record, ttl: bulkTTL.value })), 'Set TTL to ' + formatTTL(bulkTTL.value) + ' on ' + plural(selection.value.length))
    : await batch(retargetable.value.map(record => ({ ...record, value: bulkValue.value.trim() })), 'Pointed ' + plural(retargetable.value.length) + ' at ' + bulkValue.value.trim())
  if (ok) bulkDialog.value = null
}
function retargetGroup(row: TreeGroup) {
  selected.value = new Set(row.records.map(record => record.id))
  openBulk('value')
}

// ---- Single-record actions --------------------------------------------------------

const toggling = ref(new Set<string>())
async function setEnabled(record: DNSRecord, enabled: boolean) {
  toggling.value = new Set(toggling.value).add(record.id)
  try {
    await api.updateRecord(record.id, { ...record, enabled })
    await cache.invalidateQueries({ key: ['records'] })
  } catch (error) {
    toast.add({ title: 'Could not ' + (enabled ? 'enable ' : 'disable ') + trim(record.name), description: errorMessage(error), icon: 'i-lucide-circle-x', color: 'error' })
  } finally {
    const next = new Set(toggling.value)
    next.delete(record.id)
    toggling.value = next
  }
}
async function remove(record: DNSRecord) {
  const ok = await confirm({
    title: 'Delete this record?',
    description: trim(record.name) + ' ' + record.type + ' ' + record.value + ' will stop being answered locally.',
    confirmLabel: 'Delete record', danger: true
  })
  if (!ok) return
  try {
    await api.deleteRecord(record.id)
    await cache.invalidateQueries({ key: ['records'] })
    toast.add({ title: 'Record deleted', description: trim(record.name), icon: 'i-lucide-trash-2', color: 'neutral' })
  } catch (error) {
    toast.add({ title: 'Could not delete the record', description: errorMessage(error), icon: 'i-lucide-circle-x', color: 'error' })
  }
}
async function copy(text: string, what: string) {
  if (await copyText(text)) toast.add({ title: what + ' copied', description: text, icon: 'i-lucide-copy', color: 'neutral', duration: 1800 })
}
const menu = (record: DNSRecord) => [
  [
    { label: 'Edit', icon: 'i-lucide-pencil', onSelect: () => edit(record) },
    { label: 'Duplicate', icon: 'i-lucide-copy-plus', onSelect: () => create({ ...recordInput(record), enabled: true }) },
    { label: record.enabled ? 'Disable' : 'Enable', icon: record.enabled ? 'i-lucide-circle-pause' : 'i-lucide-circle-play', onSelect: () => setEnabled(record, !record.enabled) }
  ],
  [
    { label: 'Copy name', icon: 'i-lucide-copy', onSelect: () => copy(trim(record.name), 'Name') },
    { label: 'Copy value', icon: 'i-lucide-clipboard', onSelect: () => copy(record.value, 'Value') },
    { label: 'View queries', icon: 'i-lucide-scroll-text', onSelect: () => router.push({ path: '/queries', query: { name: record.name } }) },
    { label: 'Test lookup', icon: 'i-lucide-search-check', onSelect: () => router.push({ path: '/lookup', query: { name: trim(record.name), type: record.type } }) }
  ],
  [{ label: 'Delete', icon: 'i-lucide-trash-2', color: 'error' as const, onSelect: () => remove(record) }]
]

// ---- Editor and import, addressable by URL -------------------------------------------

const preset = ref<Partial<RecordInput>>()
const editing = computed(() => records.value.find(record => record.id === editParam.value))
const editorOpen = computed({
  get: () => newParam.value === '1' || !!editing.value,
  set: value => { if (!value) patchQuery(router, { new: undefined, edit: undefined, name: undefined }) }
})
function create(start?: Partial<RecordInput>) {
  preset.value = start
  patchQuery(router, { new: '1', edit: undefined })
}
function edit(record: DNSRecord) {
  patchQuery(router, { edit: record.id, new: undefined })
}
// A link such as /records?new=1&name=db.internal opens the form pre-filled.
watch([newParam, nameParam], ([isNew, name]) => {
  if (isNew === '1' && name && !preset.value) preset.value = { name }
}, { immediate: true })
watch(editorOpen, value => { if (!value) preset.value = undefined })
const importOpen = computed({
  get: () => importParam.value === '1',
  set: value => { importParam.value = value ? '1' : '' }
})

const exportItems = [[
  { label: 'Export', type: 'label' as const },
  { label: 'JSON (re-importable)', icon: 'i-lucide-braces', onSelect: () => save('json') },
  { label: 'Zone file text', icon: 'i-lucide-file-text', onSelect: () => save('zone') },
  { label: 'Hosts file (A and AAAA)', icon: 'i-lucide-file-code', onSelect: () => save('hosts') }
]]
function save(format: 'json' | 'zone' | 'hosts') {
  const list = selection.value.length ? selection.value : filtering.value ? filtered.value : records.value
  const extension = { json: 'json', zone: 'zone.txt', hosts: 'hosts.txt' }[format]
  download('quilldns-records.' + extension, exportRecords(list, format), format === 'json' ? 'application/json' : 'text/plain')
  toast.add({ title: 'Exported ' + plural(list.length), icon: 'i-lucide-download', color: 'neutral', duration: 2500 })
}

defineShortcuts({ n: () => create() })
// Escape clears the selection, but only when nothing else is open: a menu,
// dialog or panel owns the key first. A registered shortcut would cancel the
// event and leave those unable to close.
function onEscape(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.defaultPrevented || !selected.value.size) return
  if (document.querySelector('[role="dialog"], [role="listbox"], [role="menu"]')) return
  selected.value = new Set()
}
onMounted(() => window.addEventListener('keydown', onEscape))
onUnmounted(() => window.removeEventListener('keydown', onEscape))
const rowClick = (event: MouseEvent, record: DNSRecord) => {
  // Text selection and controls inside the row keep their own behaviour.
  if ((event.target as HTMLElement).closest('button, a, input, [role="menuitem"]') || window.getSelection()?.toString()) return
  edit(record)
}
</script>

<template>
  <div class="qd-page">
    <Teleport defer to="#qd-topbar-slot">
      <UDropdownMenu :items="exportItems" :content="{ align: 'end' }">
        <UButton color="neutral" variant="outline" size="sm" icon="i-lucide-download" class="hide-sm">Export</UButton>
      </UDropdownMenu>
      <UButton color="neutral" variant="outline" size="sm" icon="i-lucide-upload" class="hide-sm" @click="importOpen = true">Import</UButton>
      <UButton size="sm" icon="i-lucide-plus" class="hide-sm" @click="create()">Add record</UButton>
      <UButton size="sm" icon="i-lucide-plus" class="show-sm" aria-label="Add record" @click="create()" />
    </Teleport>

    <div class="toolbar">
      <UInput
        v-model="search" icon="i-lucide-search" placeholder="Filter by name, value, type or note…" class="search"
        aria-label="Filter records" autocomplete="off" spellcheck="false"
      >
        <template v-if="search" #trailing>
          <UButton color="neutral" variant="link" size="xs" icon="i-lucide-x" aria-label="Clear filter" @click="search = ''" />
        </template>
      </UInput>
      <USelectMenu
        v-model="types" :items="typeItems" value-key="value" multiple :search-input="false" placeholder="Any type"
        class="type-filter" aria-label="Filter by record type"
      >
        <template #item-trailing="{ item }"><span class="dim num text-xs">{{ item.count }}</span></template>
      </USelectMenu>
      <USelect v-model="status" :items="STATUSES" class="status-filter" aria-label="Filter by status" />
      <div class="spacer" />
      <div class="segmented" role="group" aria-label="Group records by">
        <button
          v-for="option in GROUPS" :key="option.value" type="button" :class="{ on: group === option.value }"
          :aria-pressed="group === option.value" :title="option.hint" @click="group = option.value"
        ><UIcon :name="option.icon" /><span>{{ option.label }}</span></button>
      </div>
      <UTooltip v-if="group !== 'flat'" :text="allCollapsed ? 'Expand all groups' : 'Collapse all groups'">
        <UButton
          color="neutral" variant="outline" :icon="allCollapsed ? 'i-lucide-unfold-vertical' : 'i-lucide-fold-vertical'" class="fold-all"
          :aria-label="allCollapsed ? 'Expand all groups' : 'Collapse all groups'" @click="toggleAll"
        />
      </UTooltip>
    </div>

    <section class="qd-card records qd-rise">
      <header class="summary">
        <span v-if="filtering"><strong>{{ formatInt(filtered.length) }}</strong> of {{ formatInt(stats.total) }} records</span>
        <span v-else><strong>{{ formatInt(stats.total) }}</strong> records in {{ stats.zones }} zone{{ stats.zones === 1 ? '' : 's' }}</span>
        <button v-if="stats.disabled" type="button" class="stat-link" @click="status = 'disabled'">{{ stats.disabled }} disabled</button>
        <button v-if="stats.unused && usageQuery.data.value" type="button" class="stat-link" :title="'Enabled records that answered no query in the selected window'" @click="status = 'unused'">{{ stats.unused }} unused</button>
        <UButton v-if="filtering" color="neutral" variant="link" size="xs" icon="i-lucide-x" @click="clearFilters">Clear filters</UButton>
        <div class="spacer" />
        <span class="usage-pick">Queries answered in
          <USelect v-model="usageWindow" :items="USAGE_WINDOWS" size="xs" variant="ghost" aria-label="Usage window" />
        </span>
      </header>

      <div v-if="recordsError && !records.length" class="qd-empty">
        <UIcon name="i-lucide-cloud-off" class="icon" /><strong>Records could not be loaded</strong>
        <span>{{ errorMessage(recordsError) }}</span>
        <UButton class="mt-2" color="neutral" variant="outline" @click="refetchRecords()">Try again</UButton>
      </div>
      <div v-else-if="isPending" class="loading"><div v-for="n in 8" :key="n" class="qd-skeleton" /></div>
      <div v-else-if="!records.length" class="qd-empty" style="padding: 56px 16px">
        <UIcon name="i-lucide-list-tree" class="icon" /><strong>No DNS records yet</strong>
        <span>Records answer chosen names locally. Everything else is forwarded to the upstream resolvers.</span>
        <div class="mt-3 flex gap-2">
          <UButton icon="i-lucide-plus" @click="create()">Add your first record</UButton>
          <UButton color="neutral" variant="outline" icon="i-lucide-upload" @click="importOpen = true">Import records</UButton>
        </div>
      </div>
      <div v-else-if="!filtered.length" class="qd-empty">
        <UIcon name="i-lucide-search-x" class="icon" /><strong>No records match these filters</strong>
        <UButton class="mt-2" color="neutral" variant="outline" @click="clearFilters">Clear filters</UButton>
      </div>

      <table v-else class="rtable" :class="'by-' + group">
        <thead>
          <tr>
            <th class="h-check">
              <input
                type="checkbox" class="check" :checked="headState.checked" :indeterminate="headState.indeterminate"
                aria-label="Select all shown records" @change="setSelected(filtered, !headState.checked)"
              >
            </th>
            <th v-for="column in COLUMNS" :key="column.key" :class="[{ right: column.right, sortable: group === 'flat' }, 'h-' + column.key]" :aria-sort="group === 'flat' && sort === column.key ? (dir === 'asc' ? 'ascending' : 'descending') : undefined">
              <button v-if="group === 'flat'" type="button" class="sort" @click="setSort(column.key)">
                {{ column.label }}<UIcon v-if="sort === column.key" :name="dir === 'asc' ? 'i-lucide-arrow-up' : 'i-lucide-arrow-down'" />
              </button>
              <template v-else>{{ column.label }}</template>
            </th>
            <th class="h-on">On</th>
            <th class="h-menu" />
          </tr>
        </thead>
        <tbody>
          <template v-for="row in rows" :key="row.key">
            <tr v-if="row.kind === 'group'" class="group" :class="{ top: row.depth === 0, shut: effectiveCollapsed.has(row.key) }" :style="{ '--depth': row.depth }">
              <td>
                <input
                  type="checkbox" class="check" :checked="checkState(row.records).checked" :indeterminate="checkState(row.records).indeterminate"
                  :aria-label="'Select all records in ' + row.label" @change="setSelected(row.records, !checkState(row.records).checked)"
                >
              </td>
              <td colspan="3">
                <div class="group-cell" :style="{ paddingLeft: row.depth * 20 + 'px' }">
                  <button type="button" class="group-toggle" :aria-expanded="!effectiveCollapsed.has(row.key)" @click="toggleGroup(row.key)">
                    <UIcon name="i-lucide-chevron-down" class="chevron" />
                    <UIcon v-if="row.depth === 0" :name="group === 'target' ? (row.domain ? 'i-lucide-crosshair' : 'i-lucide-list') : row.domain ? 'i-lucide-globe' : 'i-lucide-tag'" class="group-icon" />
                    <span class="group-name" :class="{ mono: !!row.domain }">{{ row.label }}<span v-if="row.depth > 0 && group === 'zone'" class="tail">.{{ row.domain.slice(row.label.length + 1) }}</span></span>
                  </button>
                  <span class="group-count num">{{ row.records.length }}</span>
                  <span class="group-types">{{ groupTypes(row) }}</span>
                  <span class="group-actions">
                    <UButton v-if="group === 'target' && row.domain && row.records.some(record => ['A', 'AAAA', 'CNAME', 'PTR'].includes(record.type))" size="xs" color="neutral" variant="ghost" icon="i-lucide-replace" @click="retargetGroup(row)">Retarget</UButton>
                    <UButton v-if="group === 'zone' && row.domain" size="xs" color="neutral" variant="ghost" icon="i-lucide-plus" @click="create({ name: '.' + row.domain })">Add here</UButton>
                    <CopyButton v-if="row.domain" :text="row.domain" />
                  </span>
                </div>
              </td>
              <td class="ttl" />
              <td class="right num hits">{{ groupHits(row) ? formatCount(groupHits(row)) : '' }}</td>
              <td colspan="2" />
            </tr>
            <tr
              v-else class="record" :class="{ off: !row.record.enabled, picked: selected.has(row.record.id) }" :style="{ '--depth': row.depth }"
              @click="rowClick($event, row.record)"
            >
              <td>
                <input
                  type="checkbox" class="check" :checked="selected.has(row.record.id)" :aria-label="'Select ' + trim(row.record.name)"
                  @change="setSelected([row.record], !selected.has(row.record.id))"
                >
              </td>
              <td>
                <div class="name-cell" :style="{ paddingLeft: row.depth * 20 + (group === 'flat' ? 0 : 20) + 'px' }">
                  <span class="name mono" :title="trim(row.record.name)"><span class="head">{{ row.head }}</span><span class="tail">{{ row.tail }}</span></span>
                  <UTooltip v-if="row.record.note" :text="row.record.note"><UIcon name="i-lucide-sticky-note" class="note" /></UTooltip>
                  <span v-if="!row.record.enabled" class="qd-chip">Disabled</span>
                  <CopyButton :text="trim(row.record.name)" class="reveal" />
                </div>
              </td>
              <td><TypeBadge :type="row.record.type" /></td>
              <td>
                <div class="value-cell">
                  <span class="value mono" :title="rdata(row.record)">{{ rdata(row.record) }}</span>
                  <CopyButton :text="row.record.value" class="reveal" />
                </div>
              </td>
              <td class="right num ttl">{{ formatTTL(row.record.ttl) }}</td>
              <td class="right num hits" :title="usage[row.record.name] ? 'Last answered ' + formatAgo(usage[row.record.name].last_seen) : 'No queries answered in this window'">
                <span v-if="hits(row.record)">{{ formatCount(hits(row.record)) }}</span><span v-else class="dim">—</span>
              </td>
              <td class="on">
                <MiniSwitch
                  :model-value="row.record.enabled" :busy="toggling.has(row.record.id)"
                  :label="(row.record.enabled ? 'Disable ' : 'Enable ') + trim(row.record.name)" @update:model-value="setEnabled(row.record, $event)"
                />
              </td>
              <td class="menu">
                <UDropdownMenu :items="menu(row.record)" :content="{ align: 'end' }">
                  <button type="button" class="more" :aria-label="'Actions for ' + trim(row.record.name)"><UIcon name="i-lucide-ellipsis" /></button>
                </UDropdownMenu>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </section>

    <Transition name="slide-up">
      <div v-if="selection.length" class="bulk" role="toolbar" aria-label="Bulk actions">
        <span class="bulk-count"><strong>{{ selection.length }}</strong> selected</span>
        <span class="bulk-sep" />
        <UButton size="sm" color="neutral" variant="ghost" icon="i-lucide-circle-play" :disabled="busy" @click="bulkEnable(true)">Enable</UButton>
        <UButton size="sm" color="neutral" variant="ghost" icon="i-lucide-circle-pause" :disabled="busy" @click="bulkEnable(false)">Disable</UButton>
        <UButton size="sm" color="neutral" variant="ghost" icon="i-lucide-timer" :disabled="busy" @click="openBulk('ttl')">Set TTL</UButton>
        <UButton size="sm" color="neutral" variant="ghost" icon="i-lucide-replace" :disabled="busy || !retargetable.length" @click="openBulk('value')">Retarget</UButton>
        <UButton size="sm" color="neutral" variant="ghost" icon="i-lucide-download" @click="save('json')">Export</UButton>
        <UButton size="sm" color="error" variant="ghost" icon="i-lucide-trash-2" :disabled="busy" @click="bulkDelete">Delete</UButton>
        <span class="bulk-sep" />
        <UButton size="sm" color="neutral" variant="ghost" icon="i-lucide-x" aria-label="Clear selection" @click="selected = new Set()" />
      </div>
    </Transition>

    <UModal
      :open="bulkDialog !== null" :title="bulkDialog === 'ttl' ? 'Set TTL on ' + plural(selection.length) : 'Retarget ' + plural(retargetable.length)"
      :description="bulkDialog === 'ttl' ? 'How long clients may cache these answers.' : 'Point every selected A, AAAA, CNAME and PTR record at a new value. All records change together, or none do.'"
      :ui="{ content: 'max-w-md', footer: 'justify-end' }" @update:open="(value: boolean) => { if (!value) bulkDialog = null }"
    >
      <template #body>
        <form id="bulk-form" @submit.prevent="applyBulk">
          <UFormField v-if="bulkDialog === 'ttl'" label="TTL in seconds">
            <UInput v-model.number="bulkTTL" type="number" min="1" max="86400" class="w-full" autofocus />
          </UFormField>
          <UFormField v-else label="New value" help="An IP address for A and AAAA records, a hostname for CNAME and PTR.">
            <UInput v-model="bulkValue" class="w-full mono" placeholder="10.0.0.20" autofocus autocomplete="off" spellcheck="false" />
          </UFormField>
        </form>
      </template>
      <template #footer>
        <UButton color="neutral" variant="ghost" @click="bulkDialog = null">Cancel</UButton>
        <UButton type="submit" form="bulk-form" :loading="busy" :disabled="bulkDialog === 'value' && !bulkValue.trim()">Apply</UButton>
      </template>
    </UModal>

    <RecordEditor
      v-model:open="editorOpen" :record="editing" :preset="preset"
      :usage="editing ? usage[editing.name] : undefined" :usage-window="usageWindow"
    />
    <ImportDialog v-model:open="importOpen" :existing="records" />
  </div>
</template>

<style scoped>
.toolbar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.search { flex: 1 1 280px; max-width: 440px; }
/* A select renders no element of its own to carry this component's style scope, so its width is set through :deep. */
.toolbar :deep(.type-filter) { width: 150px; flex: none; }
.toolbar :deep(.status-filter) { width: 132px; flex: none; }
.spacer { flex: 1; }
.segmented { display: flex; padding: 2px; border-radius: 8px; background: var(--qd-hover); border: 1px solid var(--qd-border); }
.segmented button {
  all: unset;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 26px;
  padding: 0 10px;
  border-radius: 6px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--qd-muted);
  cursor: pointer;
  transition: background-color .15s, color .15s, box-shadow .15s;
}
.segmented button:hover { color: var(--qd-text); }
.segmented button:focus-visible { outline: 2px solid var(--qd-accent); }
.segmented button.on { background: var(--qd-panel); color: var(--qd-text); box-shadow: 0 1px 2px rgba(15, 31, 51, .12); }
.segmented :deep(.iconify) { width: 14px; height: 14px; }

.records { overflow: clip; }
.summary { display: flex; align-items: center; gap: 12px; min-height: 44px; padding: 6px 16px; font-size: 13px; color: var(--qd-muted); border-bottom: 1px solid var(--qd-border); flex-wrap: wrap; }
.summary strong { color: var(--qd-text); font-weight: 600; }
.stat-link { all: unset; cursor: pointer; color: var(--qd-muted); border-bottom: 1px dashed var(--qd-border-strong); line-height: 1.3; }
.stat-link:hover { color: var(--qd-accent); border-color: var(--qd-accent); }
.stat-link:focus-visible { outline: 2px solid var(--qd-accent); outline-offset: 2px; }
.usage-pick { display: inline-flex; align-items: center; gap: 2px; font-size: 12px; white-space: nowrap; }
.loading { display: flex; flex-direction: column; gap: 10px; padding: 16px; }
.loading .qd-skeleton { height: 22px; }

.rtable { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: 13px; }
.h-check { width: 40px; }
.h-type { width: 76px; }
.h-value { width: 27%; }
.h-ttl { width: 64px; }
.h-queries { width: 92px; }
.h-on { width: 52px; }
.h-menu { width: 40px; }
th {
  position: sticky;
  top: var(--qd-topbar-height);
  z-index: 2;
  height: 32px;
  padding: 0 10px;
  background: var(--qd-sunken);
  border-bottom: 1px solid var(--qd-border);
  text-align: left;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: .05em;
  text-transform: uppercase;
  color: var(--qd-muted);
  white-space: nowrap;
}
th.right, td.right { text-align: right; }
.sort { all: unset; cursor: pointer; display: inline-flex; align-items: center; gap: 4px; border-radius: 4px; }
.sort:hover { color: var(--qd-text); }
.sort:focus-visible { outline: 2px solid var(--qd-accent); outline-offset: 2px; }
.sort :deep(.iconify) { width: 12px; height: 12px; }
td { height: var(--qd-row); padding: 0 10px; border-bottom: 1px solid var(--qd-border); overflow: hidden; white-space: nowrap; }
tbody tr:last-child td { border-bottom: 0; }
td:first-child, th:first-child { padding: 0 0 0 16px; }
.check { width: 15px; height: 15px; accent-color: var(--qd-accent); cursor: pointer; vertical-align: middle; margin: 0; }

.group td { background: var(--qd-sunken); height: 34px; }
.group.top td { height: 38px; border-top: 1px solid var(--qd-border); }
tbody tr.group.top:first-child td { border-top: 0; }
.group-cell { display: flex; align-items: center; gap: 10px; min-width: 0; }
.group-toggle { all: unset; display: inline-flex; align-items: center; gap: 7px; cursor: pointer; min-width: 0; border-radius: 5px; padding: 2px 4px 2px 0; }
.group-toggle:focus-visible { outline: 2px solid var(--qd-accent); }
.chevron { width: 15px; height: 15px; color: var(--qd-muted); flex: none; transition: transform .18s var(--qd-ease); }
.shut .chevron { transform: rotate(-90deg); }
.group-icon { width: 14px; height: 14px; color: var(--qd-muted); flex: none; }
.group-name { font-weight: 600; color: var(--qd-text); overflow: hidden; text-overflow: ellipsis; }
.group.top .group-name { font-size: 13.5px; }
.group-name .tail, .name .tail { color: var(--qd-dim); font-weight: 400; }
.group-count { flex: none; min-width: 20px; padding: 0 6px; height: 18px; line-height: 18px; border-radius: 99px; text-align: center; font-size: 11px; font-weight: 600; background: var(--qd-active); color: var(--qd-text-2); }
.group-types { font-size: 11.5px; color: var(--qd-dim); overflow: hidden; text-overflow: ellipsis; }
.group-actions { margin-left: auto; display: flex; align-items: center; gap: 2px; opacity: 0; transition: opacity .12s; }
.group:hover .group-actions, .group:focus-within .group-actions { opacity: 1; }

.record { cursor: pointer; transition: background-color .1s; animation: qd-fade .2s ease both; }
.record:hover { background: var(--qd-hover); }
.record.picked { background: var(--qd-accent-soft); }
.record.off .name, .record.off .value, .record.off .ttl { opacity: .5; }
.name-cell, .value-cell { display: flex; align-items: center; gap: 6px; min-width: 0; }
.name, .value { overflow: hidden; text-overflow: ellipsis; min-width: 0; }
.name .head { color: var(--qd-text); font-weight: 500; }
.value { color: var(--qd-text-2); }
.note { width: 13px; height: 13px; color: var(--qd-warn-mark); flex: none; }
.reveal { opacity: 0; }
.record:hover .reveal, .record:focus-within .reveal { opacity: 1; }
.ttl { color: var(--qd-muted); }
.hits { color: var(--qd-text-2); font-weight: 500; }
.group .hits { color: var(--qd-muted); font-weight: 600; }
.on { text-align: center; }
.menu { padding: 0 6px 0 0; }
.more { all: unset; display: grid; place-items: center; width: 26px; height: 26px; border-radius: 6px; color: var(--qd-dim); cursor: pointer; transition: background-color .12s, color .12s; }
.more:hover, .more[data-state="open"] { background: var(--qd-active); color: var(--qd-text); }
.more:focus-visible { outline: 2px solid var(--qd-accent); }

.bulk {
  position: fixed;
  left: 50%;
  bottom: 22px;
  translate: -50% 0;
  z-index: 25;
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 6px 8px 6px 14px;
  border-radius: 12px;
  background: var(--qd-panel);
  border: 1px solid var(--qd-border-strong);
  box-shadow: var(--qd-shadow-pop);
  max-width: calc(100vw - 24px);
  overflow-x: auto;
}
.bulk :deep(button) { flex: none; white-space: nowrap; }
.bulk-count { font-size: 13px; color: var(--qd-muted); white-space: nowrap; }
.bulk-count strong { color: var(--qd-text); }
.bulk-sep { width: 1px; height: 18px; background: var(--qd-border); margin: 0 6px; flex: none; }

.show-sm { display: none; }
@media (max-width: 1100px) {
  .h-queries, td.hits { display: none; }
}
@media (max-width: 900px) {
  .hide-sm { display: none; }
  .show-sm { display: inline-flex; }
  .spacer { display: none; }
  .search { max-width: none; flex-basis: 100%; }
  .toolbar :deep(.type-filter), .toolbar :deep(.status-filter) { flex: 1; width: auto; min-width: 0; }
}
@media (max-width: 720px) {
  /* Narrow screens get two-line rows instead of a squeezed table: the name on
     top with its switch, type and value underneath. */
  .rtable, .rtable tbody { display: block; }
  .rtable thead { display: none; }
  .rtable tr { display: grid; grid-template-columns: auto minmax(0, 1fr) auto auto; align-items: center; gap: 4px 8px; padding: 8px 6px 8px 12px; border-bottom: 1px solid var(--qd-border); }
  .rtable tbody tr:last-child { border-bottom: 0; }
  .rtable td { display: block; height: auto !important; padding: 0 !important; border: 0 !important; min-width: 0; }
  .rtable td:first-child, .rtable td.ttl, .rtable td.hits { display: none; }
  .record td:nth-child(2) { grid-column: 1 / 3; grid-row: 1; }
  .record td.on { grid-column: 3; grid-row: 1; }
  .record td.menu { grid-column: 4; grid-row: 1; }
  .record td:nth-child(3) { grid-column: 1; grid-row: 2; }
  .record td:nth-child(4) { grid-column: 2 / 5; grid-row: 2; }
  .record td:nth-child(3), .record td:nth-child(4) { padding-left: var(--indent, 0) !important; }
  .group { background: var(--qd-sunken); }
  .group td:nth-child(2) { grid-column: 1 / -1; background: transparent; }
  .group td:last-child { display: none; }
  .group-types, .usage-pick, .group-actions, .reveal { display: none; }
  .name-cell { padding-left: 0 !important; }
  .group-cell { padding-left: calc(var(--depth, 0) * 12px) !important; }
  .record { padding-left: calc(12px + var(--depth, 0) * 12px) !important; }
  .segmented span { display: none; }
}
@media (max-width: 520px) {
  /* The filters need the row; groups still fold one by one. */
  .fold-all { display: none; }
  .toolbar { gap: 6px; }
  .segmented button { padding-inline: 7px; }
}
</style>
