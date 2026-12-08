<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useQuery } from '@pinia/colada'
import { useToast } from '@nuxt/ui/composables'
import { api, errorMessage, type QueryEvent, type QueryLogFilter } from '../../lib/api'
import { copyText, formatClock, formatDateTime, formatDayHeading, formatInt, formatMs, trimDot } from '../../lib/format'
import { refreshNonce, refreshSeconds, useAutoRefresh } from '../../lib/live'
import { patchQuery, useDebouncedParam, useQueryParam } from '../../lib/query-state'
import { DEFAULT_RANGE, isRange, rangeOf } from '../../lib/ranges'
import RangePicker from '../../components/RangePicker.vue'
import RcodeBadge from '../../components/RcodeBadge.vue'
import SourceBadge from '../../components/SourceBadge.vue'
import TypeBadge from '../../components/TypeBadge.vue'

const router = useRouter()
const toast = useToast()

// ---- Filters, all in the URL --------------------------------------------------

const q = useQueryParam('q')
const search = useDebouncedParam(q, 300)
const name = useQueryParam('name')
const client = useQueryParam('client')
const type = useQueryParam('type', 'all')
const source = useQueryParam('source', 'all')
const rcode = useQueryParam('rcode', 'all')
const rangeParam = useQueryParam('range', DEFAULT_RANGE)
const from = useQueryParam('from')
const to = useQueryParam('to')
const sort = useQueryParam('sort', 'desc')
const cursor = useQueryParam('cursor')
const limit = useQueryParam('limit', '100')

const range = computed(() => isRange(rangeParam.value) ? rangeParam.value : DEFAULT_RANGE)
const pageSize = computed(() => [50, 100, 200, 500].includes(Number(limit.value)) ? Number(limit.value) : 100)

const KNOWN_TYPES = ['A', 'AAAA', 'CNAME', 'HTTPS', 'MX', 'NS', 'PTR', 'SOA', 'SRV', 'SVCB', 'TXT']
const typeItems = computed(() => [
  { label: 'Any type', value: 'all' },
  ...[...new Set([...KNOWN_TYPES, ...(type.value !== 'all' ? [type.value] : [])])].sort().map(value => ({ label: value, value }))
])
const SOURCES = [
  { label: 'Any source', value: 'all' }, { label: 'Local records', value: 'local' },
  { label: 'Cache', value: 'cache' }, { label: 'Upstream', value: 'upstream' }, { label: 'Unanswered', value: 'error' }
]
const rcodeItems = computed(() => [
  { label: 'Any response', value: 'all' }, { label: 'Errors only', value: '!NOERROR' },
  ...[...new Set(['NOERROR', 'NXDOMAIN', 'SERVFAIL', 'REFUSED', ...(rcode.value !== 'all' && rcode.value !== '!NOERROR' ? [rcode.value] : [])])].map(value => ({ label: value, value }))
])
const SIZES = [50, 100, 200, 500].map(value => ({ label: value + ' per page', value: String(value) }))

/** Everything that defines the result set, without paging. */
const scope = computed(() => ({
  q: q.value, name: name.value, client: client.value,
  type: type.value === 'all' ? '' : type.value,
  source: source.value === 'all' ? '' : source.value,
  rcode: rcode.value === 'all' ? '' : rcode.value,
  range: from.value ? '' : range.value, from: from.value, to: to.value
}))
const scopeKey = computed(() => JSON.stringify(scope.value))

// A relative range is resolved when the request is made, so "last hour"
// always ends now, on every refresh.
function build(extra: Partial<QueryLogFilter> = {}): QueryLogFilter {
  const { range: relative, from: since, to: until, ...rest } = scope.value
  return {
    ...rest,
    since: since || new Date(Date.now() - rangeOf(relative || DEFAULT_RANGE).seconds * 1000).toISOString(),
    until: until || undefined,
    ...extra
  }
}

// Changing what is searched always returns to the first page.
const trail = ref<string[]>([])
watch([scopeKey, sort, limit], () => {
  trail.value = []
  if (cursor.value) cursor.value = ''
})

const pageQuery = useQuery({
  key: () => ['queries', scopeKey.value, sort.value, cursor.value, pageSize.value],
  query: () => api.queries(build({ sort: sort.value === 'asc' ? 'asc' : 'desc', cursor: cursor.value ? Number(cursor.value) : undefined, limit: pageSize.value })),
  placeholderData: previous => previous
})
// Counting is the expensive part, so it runs when the filters change or on a
// manual refresh, not on every live tick.
const countQuery = useQuery({
  key: () => ['queries-count', scopeKey.value],
  query: () => api.queries(build({ limit: 1, count: true })),
  placeholderData: previous => previous
})
watch(refreshNonce, () => { void countQuery.refetch() })

const live = computed(() => !cursor.value && sort.value !== 'asc' && !to.value && refreshSeconds.value > 0)
useAutoRefresh(() => { if (!cursor.value && !to.value) return pageQuery.refetch() })

const events = computed(() => pageQuery.data.value?.data ?? [])
const total = computed(() => countQuery.data.value?.total)
const stale = computed(() => pageQuery.isPlaceholderData.value)

// Rows that arrived since the last refresh get a brief highlight.
const fresh = ref(new Set<number>())
let newest: number | null = null
let newestScope = ''
watch(events, list => {
  const key = scopeKey.value + sort.value + cursor.value
  const top = list.reduce((max, event) => Math.max(max, event.id ?? 0), 0)
  fresh.value = key === newestScope && newest !== null ? new Set(list.filter(event => (event.id ?? 0) > newest!).map(event => event.id!)) : new Set()
  newest = top
  newestScope = key
})

interface Row { kind: 'day', key: string, label: string } 
type TableRow = Row | { kind: 'event', key: string, event: QueryEvent }
const rows = computed<TableRow[]>(() => {
  const out: TableRow[] = []
  let day = ''
  events.value.forEach((event, index) => {
    const current = new Date(event.time).toDateString()
    if (current !== day) {
      day = current
      if (index > 0 || current !== new Date().toDateString()) out.push({ kind: 'day', key: 'day-' + current, label: formatDayHeading(event.time) })
    }
    out.push({ kind: 'event', key: String(event.id ?? index), event })
  })
  return out
})

const host = (address: string) => address.replace(/:\d+$/, '').replace(/^\[(.*)\]$/, '$1')

const chips = computed(() => [
  ...(name.value ? [{ key: 'name', label: 'Name contains', value: trimDot(name.value), clear: () => { name.value = '' } }] : []),
  ...(client.value ? [{ key: 'client', label: 'Client', value: client.value, clear: () => { client.value = '' } }] : [])
])
const filtering = computed(() => !!(q.value || name.value || client.value || scope.value.type || scope.value.source || scope.value.rcode))
function clearFilters() {
  search.value = ''
  patchQuery(router, { q: undefined, name: undefined, client: undefined, type: undefined, source: undefined, rcode: undefined })
}

function older() {
  const next = pageQuery.data.value?.next_cursor
  if (!next) return
  trail.value = [...trail.value, cursor.value]
  cursor.value = String(next)
  window.scrollTo({ top: 0 })
}
function newer() {
  const previous = trail.value[trail.value.length - 1] ?? ''
  trail.value = trail.value.slice(0, -1)
  cursor.value = previous
  window.scrollTo({ top: 0 })
}
function first() {
  trail.value = []
  cursor.value = ''
}

const exportPath = computed(() => { void pageQuery.data.value; return api.queriesExportPath(build({ sort: sort.value === 'asc' ? 'asc' : 'desc' })) })

async function copy(text: string) {
  if (await copyText(text)) toast.add({ title: 'Copied', description: text, icon: 'i-lucide-copy', color: 'neutral', duration: 1800 })
}
const menu = (event: QueryEvent) => [
  [
    { label: 'Only this name', icon: 'i-lucide-filter', onSelect: () => { name.value = event.name } },
    { label: 'Only this client', icon: 'i-lucide-monitor', onSelect: () => { client.value = host(event.client) } },
    { label: 'Copy name', icon: 'i-lucide-copy', onSelect: () => copy(trimDot(event.name)) }
  ],
  [
    { label: 'Look up now', icon: 'i-lucide-search-check', onSelect: () => router.push({ path: '/lookup', query: { name: trimDot(event.name), type: event.type } }) },
    event.source === 'local'
      ? { label: 'Show the local record', icon: 'i-lucide-list-tree', onSelect: () => router.push({ path: '/records', query: { q: trimDot(event.name) } }) }
      : { label: 'Answer this name locally…', icon: 'i-lucide-plus', onSelect: () => router.push({ path: '/records', query: { new: '1', name: trimDot(event.name) } }) }
  ]
]
const slow = (ms: number) => ms >= 250
</script>

<template>
  <div class="qd-page">
    <Teleport defer to="#qd-topbar-slot">
      <RangePicker v-model="rangeParam" v-model:from="from" v-model:to="to" custom />
    </Teleport>

    <div class="toolbar">
      <UInput
        v-model="search" icon="i-lucide-search" placeholder="Search names and clients…" class="search"
        aria-label="Search queries" autocomplete="off" spellcheck="false"
      >
        <template v-if="search" #trailing>
          <UButton color="neutral" variant="link" size="xs" icon="i-lucide-x" aria-label="Clear search" @click="search = ''" />
        </template>
      </UInput>
      <USelect v-model="type" :items="typeItems" class="pick" aria-label="Filter by query type" />
      <USelect v-model="source" :items="SOURCES" class="pick wide" aria-label="Filter by answer source" />
      <USelect v-model="rcode" :items="rcodeItems" class="pick wide" aria-label="Filter by response code" />
      <TransitionGroup name="list" tag="div" class="chips">
        <span v-for="chip in chips" :key="chip.key" class="chip">
          <span class="chip-label">{{ chip.label }}</span><span class="mono chip-value">{{ chip.value }}</span>
          <button type="button" :aria-label="'Remove filter: ' + chip.label" @click="chip.clear"><UIcon name="i-lucide-x" /></button>
        </span>
      </TransitionGroup>
      <UButton v-if="filtering" color="neutral" variant="link" size="xs" icon="i-lucide-x" @click="clearFilters">Clear filters</UButton>
    </div>

    <section class="qd-card log qd-rise">
      <header class="summary">
        <span>
          <strong>{{ total === undefined ? '…' : formatInt(total) }}</strong> {{ total === 1 ? 'query' : 'queries' }}
          <template v-if="from"> from {{ formatDateTime(from) }} to {{ to ? formatDateTime(to) : 'now' }}</template>
          <template v-else> in the {{ rangeOf(range).label.toLowerCase() }}</template>
        </span>
        <span v-if="live" class="qd-chip good"><span class="dot" />Live</span>
        <span v-else-if="cursor" class="qd-chip">Paused while paging</span>
        <div class="spacer" />
        <UButton color="neutral" variant="ghost" size="xs" :icon="sort === 'asc' ? 'i-lucide-arrow-up-narrow-wide' : 'i-lucide-arrow-down-wide-narrow'" @click="sort = sort === 'asc' ? 'desc' : 'asc'">
          {{ sort === 'asc' ? 'Oldest first' : 'Newest first' }}
        </UButton>
        <USelect v-model="limit" :items="SIZES" size="xs" variant="ghost" aria-label="Rows per page" class="hide-sm" />
        <UButton :to="exportPath" external download color="neutral" variant="outline" size="xs" icon="i-lucide-download" class="hide-sm">CSV</UButton>
      </header>

      <div v-if="pageQuery.error.value && !events.length" class="qd-empty">
        <UIcon name="i-lucide-cloud-off" class="icon" /><strong>The query log could not be loaded</strong>
        <span>{{ errorMessage(pageQuery.error.value) }}</span>
        <UButton class="mt-2" color="neutral" variant="outline" @click="pageQuery.refetch()">Try again</UButton>
      </div>
      <div v-else-if="pageQuery.isPending.value" class="loading"><div v-for="n in 12" :key="n" class="qd-skeleton" /></div>
      <div v-else-if="!events.length" class="qd-empty" style="padding: 56px 16px">
        <UIcon name="i-lucide-scroll-text" class="icon" />
        <strong>{{ filtering ? 'No queries match these filters' : 'No queries in this time range' }}</strong>
        <span v-if="filtering">Try a wider time range or fewer filters.</span>
        <UButton v-if="filtering" class="mt-2" color="neutral" variant="outline" @click="clearFilters">Clear filters</UButton>
      </div>
      <table v-else class="qlog" :class="stale ? 'qd-stale' : 'qd-fresh'">
        <thead>
          <tr>
            <th class="h-time">Time</th><th class="h-client">Client</th><th>Name</th><th class="h-type">Type</th>
            <th class="h-source">Answered by</th><th class="h-rcode">Response</th><th class="h-ms right">Duration</th><th class="h-menu" />
          </tr>
        </thead>
        <tbody>
          <template v-for="row in rows" :key="row.key">
            <tr v-if="row.kind === 'day'" class="day"><td colspan="8">{{ row.label }}</td></tr>
            <tr v-else :class="{ fresh: fresh.has(row.event.id ?? -1), problem: row.event.rcode !== 'NOERROR' }">
              <td class="num time" :title="formatDateTime(row.event.time)">{{ formatClock(row.event.time) }}</td>
              <td class="client">
                <button type="button" class="cell-link mono" :title="'Filter by client ' + host(row.event.client)" @click="client = host(row.event.client)">{{ host(row.event.client) }}</button>
              </td>
              <td class="qname">
                <button type="button" class="cell-link mono" :title="trimDot(row.event.name)" @click="name = row.event.name">{{ trimDot(row.event.name) }}</button>
              </td>
              <td class="type"><TypeBadge :type="row.event.type" /></td>
              <td class="source"><SourceBadge :source="row.event.source" /></td>
              <td class="rcode"><RcodeBadge :rcode="row.event.rcode" /></td>
              <td class="right num ms" :class="{ slow: slow(row.event.duration_ms) }">{{ formatMs(row.event.duration_ms) }}</td>
              <td class="menu">
                <UDropdownMenu :items="menu(row.event)" :content="{ align: 'end' }">
                  <button type="button" class="more" :aria-label="'Actions for ' + trimDot(row.event.name)"><UIcon name="i-lucide-ellipsis" /></button>
                </UDropdownMenu>
              </td>
            </tr>
          </template>
        </tbody>
      </table>

      <footer v-if="events.length" class="pager">
        <span class="muted">{{ events.length }} rows{{ cursor ? '' : ' · most recent' }}</span>
        <div class="spacer" />
        <UButton v-if="cursor" color="neutral" variant="ghost" size="sm" icon="i-lucide-chevrons-left" @click="first">{{ sort === 'asc' ? 'Oldest' : 'Newest' }}</UButton>
        <UButton color="neutral" variant="outline" size="sm" icon="i-lucide-chevron-left" :disabled="!cursor" @click="newer">{{ sort === 'asc' ? 'Older' : 'Newer' }}</UButton>
        <UButton color="neutral" variant="outline" size="sm" trailing-icon="i-lucide-chevron-right" :disabled="!pageQuery.data.value?.next_cursor" @click="older">{{ sort === 'asc' ? 'Newer' : 'Older' }}</UButton>
      </footer>
    </section>
  </div>
</template>

<style scoped>
.toolbar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.search { flex: 1 1 260px; max-width: 400px; }
/* A select renders no element of its own to carry this component's style scope, so its width is set through :deep. */
.toolbar :deep(.pick) { width: 128px; flex: none; }
.toolbar :deep(.pick.wide) { width: 152px; }
.spacer { flex: 1; }
.chips { display: flex; gap: 6px; flex-wrap: wrap; position: relative; }
.chips:empty { display: none; }
.chip { display: inline-flex; align-items: center; gap: 6px; height: 32px; padding: 0 4px 0 10px; border-radius: 8px; background: var(--qd-accent-soft); color: var(--qd-text); font-size: 12.5px; max-width: 100%; }
.chip-label { color: var(--qd-muted); white-space: nowrap; }
.chip-value { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 280px; }
.chip button { all: unset; display: grid; place-items: center; width: 22px; height: 22px; border-radius: 6px; cursor: pointer; color: var(--qd-muted); }
.chip button:hover { background: var(--qd-active); color: var(--qd-text); }
.chip button:focus-visible { outline: 2px solid var(--qd-accent); }

.log { overflow: clip; }
.summary { display: flex; align-items: center; gap: 10px; min-height: 44px; padding: 6px 12px 6px 16px; font-size: 13px; color: var(--qd-muted); border-bottom: 1px solid var(--qd-border); flex-wrap: wrap; }
.summary strong { color: var(--qd-text); font-weight: 600; }
.loading { display: flex; flex-direction: column; gap: 10px; padding: 16px; }
.loading .qd-skeleton { height: 20px; }

.qlog { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: 13px; }
.h-time { width: 92px; }
.h-client { width: 16%; }
.h-type { width: 78px; }
.h-source { width: 124px; }
.h-rcode { width: 128px; }
.h-ms { width: 96px; }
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
th:first-child, td:first-child { padding-left: 16px; }
.right { text-align: right; }
td { height: 34px; padding: 0 10px; border-bottom: 1px solid var(--qd-border); overflow: hidden; white-space: nowrap; text-overflow: ellipsis; color: var(--qd-text-2); }
tbody tr:last-child td { border-bottom: 0; }
tbody tr { transition: background-color .1s; }
tbody tr:not(.day):hover { background: var(--qd-hover); }
tr.fresh { animation: qd-flash 1.6s ease-out both; }
.day td { height: 28px; background: var(--qd-sunken); font-size: 11px; font-weight: 600; letter-spacing: .05em; text-transform: uppercase; color: var(--qd-muted); }
.time { color: var(--qd-muted); }
.cell-link { all: unset; cursor: pointer; display: block; max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--qd-text); border-radius: 4px; font-family: var(--font-mono); font-size: 12.2px; }
.client .cell-link { color: var(--qd-text-2); }
.cell-link:hover { color: var(--qd-accent); text-decoration: underline; text-underline-offset: 3px; }
.cell-link:focus-visible { outline: 2px solid var(--qd-accent); outline-offset: -2px; }
.ms { color: var(--qd-text-2); }
.ms.slow { color: var(--qd-warn); font-weight: 600; }
.menu { padding: 0 6px 0 0; }
.more { all: unset; display: grid; place-items: center; width: 26px; height: 26px; border-radius: 6px; color: var(--qd-dim); cursor: pointer; transition: background-color .12s, color .12s; }
.more:hover, .more[data-state="open"] { background: var(--qd-active); color: var(--qd-text); }
.more:focus-visible { outline: 2px solid var(--qd-accent); }
.pager { display: flex; align-items: center; gap: 8px; padding: 10px 12px 10px 16px; border-top: 1px solid var(--qd-border); font-size: 12px; }

@media (max-width: 1100px) {
  .h-source, td.source { display: none; }
}
@media (max-width: 900px) {
  .search { max-width: none; flex-basis: 100%; }
  .toolbar :deep(.pick), .toolbar :deep(.pick.wide) { flex: 1; width: auto; min-width: 0; }
  .hide-sm, .summary :deep(.hide-sm) { display: none; }
}
@media (max-width: 520px) {
  /* Three filters do not fit side by side: two on a row, the third below. */
  .toolbar :deep(.pick), .toolbar :deep(.pick.wide) { flex: 0 1 calc(50% - 4px); }
}
@media (max-width: 720px) {
  /* Two-line rows on narrow screens: time, name and response on top; type,
     client and duration underneath. */
  .qlog, .qlog tbody { display: block; }
  .qlog thead { display: none; }
  .qlog tr { display: grid; grid-template-columns: 58px minmax(0, 1fr) auto; align-items: center; gap: 3px 8px; padding: 7px 12px; border-bottom: 1px solid var(--qd-border); }
  .qlog tbody tr:last-child { border-bottom: 0; }
  .qlog td { display: block; height: auto; padding: 0 !important; border: 0; min-width: 0; }
  .qlog td.source, .qlog td.menu { display: none; }
  td.time { grid-column: 1; grid-row: 1; font-size: 12px; }
  td.qname { grid-column: 2; grid-row: 1; }
  td.rcode { grid-column: 3; grid-row: 1; text-align: right; }
  td.type { grid-column: 1; grid-row: 2; }
  td.client { grid-column: 2; grid-row: 2; }
  td.ms { grid-column: 3; grid-row: 2; font-size: 12px; }
  .day { background: var(--qd-sunken); }
  .day td { grid-column: 1 / -1; background: transparent; }
  .summary { padding: 8px 12px; }
}
</style>
