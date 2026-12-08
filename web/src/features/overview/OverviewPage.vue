<script setup lang="ts">
import { computed } from 'vue'
import { useQuery } from '@pinia/colada'
import { api } from '../../lib/api'
import { useAutoRefresh } from '../../lib/live'
import { useQueryParam } from '../../lib/query-state'
import { DEFAULT_RANGE, isRange, rangeOf } from '../../lib/ranges'
import { useRecords, useResolver, useSystem } from '../../lib/shared'
import { formatAgo, formatClockShort, formatCount, formatDateTime, formatDay, formatInt, formatMs, formatMsShort, formatPercent, formatRate, trimDot } from '../../lib/format'
import BarList, { type BarItem } from '../../components/BarList.vue'
import RangePicker from '../../components/RangePicker.vue'
import SegmentBar from '../../components/SegmentBar.vue'
import StatCard from '../../components/StatCard.vue'
import TimeChart, { type ChartSeries } from '../../components/TimeChart.vue'

const rangeParam = useQueryParam('range', DEFAULT_RANGE)
const range = computed(() => isRange(rangeParam.value) ? rangeParam.value : DEFAULT_RANGE)
const preset = computed(() => rangeOf(range.value))

// A range change keeps the previous render on screen (dimmed) until the new
// data arrives, instead of collapsing the page into skeletons.
const overviewQuery = useQuery({ key: () => ['overview', range.value], query: () => api.overview(range.value), placeholderData: previous => previous })
const topsQuery = useQuery({ key: () => ['tops', range.value], query: () => api.tops(range.value, 8), placeholderData: previous => previous })
const summaryQuery = useQuery({ key: ['summary'], query: api.summary })
const { data: resolver, refetch: refetchResolver } = useResolver()
const { data: system } = useSystem()
const { data: records } = useRecords()

useAutoRefresh(() => Promise.all([
  overviewQuery.refetch(), topsQuery.refetch(), summaryQuery.refetch(), refetchResolver()
]))

const overview = computed(() => overviewQuery.data.value)
const tops = computed(() => topsQuery.data.value?.data)
const loading = computed(() => !overview.value)
const stale = computed(() => overviewQuery.isPlaceholderData.value)
const current = computed(() => overview.value?.current)
const previous = computed(() => overview.value?.previous)
const hasTraffic = computed(() => (current.value?.queries ?? 0) > 0)

// ---- Headline numbers --------------------------------------------------------

interface Delta { text?: string, direction: 'up' | 'down' | 'flat' }
// A change is only shown against a previous period that holds enough traffic
// to mean something. A resolver installed last week has no "previous 30 days",
// and a sliver of data there would turn every figure into ">999%".
const comparable = computed(() => {
  const before = previous.value?.queries ?? 0
  return before >= 20 && before >= (current.value?.queries ?? 0) * 0.05
})
/** Relative change, e.g. +12.4%. Absent when there is nothing to compare with. */
function relative(now: number, before: number): Delta {
  if (!(before > 0) || !comparable.value) return { direction: 'flat' }
  const change = (now - before) / before
  if (Math.abs(change) < 0.0005) return { text: '0%', direction: 'flat' }
  const percent = Math.abs(change * 100)
  const text = percent > 999 ? '>999%' : (change > 0 ? '+' : '−') + (percent >= 100 ? percent.toFixed(0) : percent.toFixed(1)) + '%'
  return { text, direction: change > 0 ? 'up' : 'down' }
}
/** Change of a share in percentage points, e.g. +2.1 pt. */
function points(now: number, before: number): Delta {
  if (!comparable.value || !Number.isFinite(now) || !Number.isFinite(before)) return { direction: 'flat' }
  const change = (now - before) * 100
  if (Math.abs(change) < 0.05) return { text: '0 pt', direction: 'flat' }
  return { text: (change > 0 ? '+' : '−') + Math.abs(change).toFixed(1) + ' pt', direction: change > 0 ? 'up' : 'down' }
}
const tone = (delta: Delta, better: 'up' | 'down') => delta.direction === 'flat' || !delta.text ? 'neutral' : delta.direction === better ? 'good' : 'bad'

const hitRate = (stats?: { cache: number, upstream: number }) => stats && stats.cache + stats.upstream > 0 ? stats.cache / (stats.cache + stats.upstream) : NaN
const failRate = (stats?: { failures: number, queries: number }) => stats && stats.queries > 0 ? stats.failures / stats.queries : NaN

const compareLabel = computed(() => 'Compared with the ' + preset.value.label.replace('Last ', '') .replace(/^hour$/, '1 hour') + ' before')
const queriesDelta = computed(() => relative(current.value?.queries ?? 0, previous.value?.queries ?? 0))
const latencyDelta = computed(() => relative(current.value?.p95_latency_ms ?? 0, previous.value?.p95_latency_ms ?? 0))
const hitDelta = computed(() => points(hitRate(current.value), hitRate(previous.value)))
const failDelta = computed(() => points(failRate(current.value), failRate(previous.value)))

// ---- Series ------------------------------------------------------------------

// The newest bucket is still filling. Volume is charted as a rate over the
// time that has actually elapsed, so the right edge does not dive toward
// zero; a bucket that has barely started is too noisy to plot at all.
const frame = computed(() => {
  const series = overview.value?.series ?? []
  const width = overview.value?.bucket_seconds ?? 60
  if (!series.length) return { points: series, width, lastSeconds: width }
  const end = new Date(overview.value!.end).getTime()
  const lastStart = new Date(series[series.length - 1].time).getTime()
  const elapsed = Math.min(width, Math.max(0, (end - lastStart) / 1000))
  // …unless it holds the only traffic there is, as on a fresh install.
  const drop = elapsed < width * 0.25 && series.slice(0, -1).some(point => point.queries > 0)
  return { points: drop ? series.slice(0, -1) : series, width, lastSeconds: drop ? width : Math.max(elapsed, Math.min(width, 60)) }
})
const times = computed(() => frame.value.points.map(point => new Date(point.time).getTime()))
const seconds = (index: number) => index === frame.value.points.length - 1 ? frame.value.lastSeconds : frame.value.width

const rateUnit = computed(() => {
  let max = 0
  frame.value.points.forEach((point, index) => { max = Math.max(max, point.queries / seconds(index)) })
  if (max >= 1) return { factor: 1, suffix: '/s', name: 'second' }
  if (max * 60 >= 1) return { factor: 60, suffix: '/min', name: 'minute' }
  return { factor: 3600, suffix: '/h', name: 'hour' }
})
const formatRateValue = (value: number) => (value >= 100 ? formatCount(value) : value >= 10 ? value.toFixed(1) : value.toFixed(2).replace(/\.?0+$/, '') || '0') + rateUnit.value.suffix
const rate = (pick: (point: (typeof frame.value.points)[number]) => number) =>
  frame.value.points.map((point, index) => pick(point) / seconds(index) * rateUnit.value.factor)

const trafficSeries = computed<ChartSeries[]>(() => [
  { key: 'local', label: 'Local records', color: 'var(--qd-local)', values: rate(point => point.local) },
  { key: 'cache', label: 'Cache', color: 'var(--qd-cache)', values: rate(point => point.cache) },
  { key: 'upstream', label: 'Upstream', color: 'var(--qd-upstream)', values: rate(point => point.upstream) }
])
const trafficNote = (index: number) => formatInt(frame.value.points[index].queries) + ' queries in this interval'

const latencySeries = computed<ChartSeries[]>(() => {
  const pick = (key: 'p50_latency_ms' | 'p95_latency_ms' | 'p99_latency_ms') =>
    frame.value.points.map(point => point.queries > 0 ? point[key] : null)
  return [
    { key: 'p50', label: 'p50 (median)', color: 'var(--qd-p50)', values: pick('p50_latency_ms') },
    { key: 'p95', label: 'p95', color: 'var(--qd-p95)', values: pick('p95_latency_ms') },
    { key: 'p99', label: 'p99', color: 'var(--qd-p99)', values: pick('p99_latency_ms') }
  ]
})

const errorTimes = computed(() => (overview.value?.series ?? []).map(point => new Date(point.time).getTime()))
const errorSeries = computed<ChartSeries[]>(() => [
  { key: 'nxdomain', label: 'NXDOMAIN', color: 'var(--qd-warn-mark)', values: (overview.value?.series ?? []).map(point => point.nxdomain) },
  { key: 'failures', label: 'Failures', color: 'var(--qd-bad-mark)', values: (overview.value?.series ?? []).map(point => point.failures) }
])

const closed = computed(() => (overview.value?.series ?? []).slice(0, -1))
const sparks = computed(() => ({
  queries: closed.value.map(point => point.queries),
  latency: closed.value.map(point => point.queries ? point.p95_latency_ms : null),
  hit: closed.value.map(point => point.cache + point.upstream > 0 ? point.cache / (point.cache + point.upstream) : null),
  failures: closed.value.map(point => point.failures)
}))

// ---- Breakdown ---------------------------------------------------------------

const sources = computed(() => {
  const stats = current.value
  const total = stats?.queries ?? 0
  const other = Math.max(0, total - (stats?.local ?? 0) - (stats?.cache ?? 0) - (stats?.upstream ?? 0))
  const rows = [
    { key: 'local', label: 'Local records', hint: 'Answered from your overrides', value: stats?.local ?? 0, color: 'var(--qd-local)', latency: stats?.local_avg_latency_ms },
    { key: 'cache', label: 'Cache', hint: 'Recent upstream answers', value: stats?.cache ?? 0, color: 'var(--qd-cache)', latency: stats?.cache_avg_latency_ms },
    { key: 'upstream', label: 'Upstream', hint: 'Forwarded to a resolver', value: stats?.upstream ?? 0, color: 'var(--qd-upstream)', latency: stats?.upstream_avg_latency_ms }
  ]
  if (other > 0) rows.push({ key: 'error', label: 'Unanswered', hint: 'Refused or failed before an answer', value: other, color: 'var(--qd-dim)', latency: undefined })
  return { rows, total }
})

const windowQuery = computed(() => range.value === DEFAULT_RANGE ? {} : { range: range.value })
const domainItems = computed<BarItem[]>(() => (tops.value?.domains ?? []).map(entry => ({
  key: entry.value, label: trimDot(entry.value), value: entry.count,
  to: { path: '/queries', query: { ...windowQuery.value, name: entry.value } }
})))
const clientItems = computed<BarItem[]>(() => (tops.value?.clients ?? []).map(entry => ({
  key: entry.value, label: entry.value, value: entry.count,
  to: { path: '/queries', query: { ...windowQuery.value, client: entry.value } }
})))
const problemItems = computed<BarItem[]>(() => (tops.value?.problems ?? []).map(entry => ({
  key: entry.name + entry.rcode, label: trimDot(entry.name), value: entry.count,
  tag: entry.rcode, tagTone: entry.rcode === 'NXDOMAIN' ? 'warn' : 'bad',
  to: { path: '/queries', query: { ...windowQuery.value, name: entry.name, rcode: entry.rcode } }
})))
const typeItems = computed<BarItem[]>(() => (tops.value?.types ?? []).map(entry => ({
  key: entry.value, label: entry.value, value: entry.count,
  to: { path: '/queries', query: { ...windowQuery.value, type: entry.value } }
})))
const rcodeItems = computed<BarItem[]>(() => (tops.value?.rcodes ?? []).map(entry => ({
  key: entry.value, label: entry.value, value: entry.count,
  to: { path: '/queries', query: { ...windowQuery.value, rcode: entry.value } }
})))

// Rankings read the raw log, which is bounded; say so when they cover less
// than the selected range instead of silently showing partial numbers.
const coverage = computed(() => {
  const since = tops.value?.covered_since
  if (!since || !overview.value) return ''
  const gap = new Date(since).getTime() - new Date(overview.value.start).getTime()
  return gap > preset.value.seconds * 1000 * 0.02 ? since : ''
})
const coverageLabel = computed(() => coverage.value ? 'since ' + formatDay(coverage.value) + ', ' + formatClockShort(coverage.value) : '')

const footnote = computed(() => [
  overview.value ? preset.value.label + ': ' + formatDateTime(overview.value.start) + ' → now.' : '',
  coverage.value ? 'Rankings reach back to ' + formatDateTime(coverage.value) + ', as far as the query log is kept; charts and totals cover the whole range.' : '',
  records.value ? formatInt(records.value.data.filter(record => record.enabled).length) + ' local records are being served.' : ''
].filter(Boolean).join(' '))

// ---- Health ------------------------------------------------------------------

const upstreams = computed(() => resolver.value?.upstreams ?? [])
const cache = computed(() => resolver.value?.cache)
const lifetimeHit = computed(() => cache.value && cache.value.hits + cache.value.misses > 0 ? cache.value.hits / (cache.value.hits + cache.value.misses) : NaN)
const alerts = computed(() => {
  const out: { key: string, tone: 'warn' | 'bad', icon: string, title: string, text: string, to: string, action: string }[] = []
  const down = upstreams.value.filter(upstream => upstream.status !== 'healthy')
  if (down.length) {
    out.push({
      key: 'upstreams', tone: down.length === upstreams.value.length ? 'bad' : 'warn', icon: 'i-lucide-server-crash',
      title: down.length === upstreams.value.length ? 'Every upstream resolver is failing' : down.length + ' upstream resolver' + (down.length > 1 ? 's are' : ' is') + ' not healthy',
      text: down.map(upstream => upstream.address + (upstream.last_error ? ' — ' + upstream.last_error : '')).join(' · '),
      to: '/settings/upstreams', action: 'Review upstreams'
    })
  }
  const dropped = summaryQuery.data.value?.dropped_logs ?? 0
  if (dropped > 0) {
    out.push({
      key: 'dropped', tone: 'warn', icon: 'i-lucide-database-zap',
      title: formatInt(dropped) + ' queries were answered but not logged',
      text: 'The log writer could not keep up since the last restart. Answers were not affected; history and rankings are missing those queries.',
      to: '/settings/storage', action: 'Storage details'
    })
  }
  return out
})
const statusLabel = { healthy: 'Healthy', failing: 'Failing', cooling: 'Cooling down' }
const statusTone = { healthy: 'good', failing: 'bad', cooling: 'warn' }
</script>

<template>
  <div class="qd-page">
    <Teleport defer to="#qd-topbar-slot"><RangePicker v-model="rangeParam" /></Teleport>

    <TransitionGroup name="list" tag="div" class="alerts">
      <div v-for="alert in alerts" :key="alert.key" class="alert" :class="alert.tone" role="status">
        <UIcon :name="alert.icon" class="alert-icon" />
        <div class="alert-text"><strong>{{ alert.title }}</strong><span>{{ alert.text }}</span></div>
        <UButton :to="alert.to" size="sm" color="neutral" variant="outline">{{ alert.action }}</UButton>
      </div>
    </TransitionGroup>

    <div v-if="overview && !hasTraffic && !previous?.queries" class="qd-card qd-rise">
      <div class="qd-empty" style="padding: 40px 16px">
        <UIcon name="i-lucide-radio-tower" class="icon" />
        <strong>No DNS queries in the {{ preset.label.toLowerCase() }}</strong>
        <span>Point a client or your router at this server to see traffic here.</span>
        <code v-if="system" class="mono hint">dig @{{ system.runtime.dns_listen.replace(/^(0\.0\.0\.0|\[::\])?:/, '&lt;this-host&gt; -p ') }} example.com</code>
        <div class="mt-3 flex gap-2">
          <UButton to="/records?new=1" icon="i-lucide-plus">Add a record</UButton>
          <UButton to="/lookup" color="neutral" variant="outline" icon="i-lucide-search-check">Test a lookup</UButton>
        </div>
      </div>
    </div>

    <div class="qd-grid" :class="stale ? 'qd-stale' : 'qd-fresh'">
      <StatCard
        class="col-3 sm-half" label="Queries" :index="0" :loading="loading" :value="current?.queries ?? 0" :format="formatCount"
        :delta="queriesDelta.text" :direction="queriesDelta.direction" :compare="compareLabel"
        :spark="sparks.queries" spark-color="var(--qd-accent)"
      >
        {{ formatRate((current?.queries ?? 0) / preset.seconds) }} on average
        <template v-if="tops"> · {{ formatCount(tops.unique_clients) }} clients</template>
      </StatCard>
      <StatCard
        class="col-3 sm-half" label="Response time · p95" :index="1" :loading="loading" :value="current?.p95_latency_ms ?? 0" :format="formatMs"
        :delta="latencyDelta.text" :direction="latencyDelta.direction" :tone="tone(latencyDelta, 'down')" :compare="compareLabel"
        :spark="sparks.latency" spark-color="var(--qd-p95)"
      >
        median {{ formatMs(current?.p50_latency_ms) }} · p99 {{ formatMs(current?.p99_latency_ms) }}
      </StatCard>
      <StatCard
        class="col-3 sm-half" label="Cache hit rate" :index="2" :loading="loading" :value="hitRate(current)" :format="value => formatPercent(value)"
        :delta="hitDelta.text" :direction="hitDelta.direction" :tone="tone(hitDelta, 'up')" :compare="compareLabel"
        :spark="sparks.hit" spark-color="var(--qd-cache)"
      >
        {{ formatCount(current?.cache) }} of {{ formatCount((current?.cache ?? 0) + (current?.upstream ?? 0)) }} forwarded lookups
      </StatCard>
      <StatCard
        class="col-3 sm-half" label="Failure rate" :index="3" :loading="loading" :value="failRate(current)" :format="value => formatPercent(value, 2)"
        :delta="failDelta.text" :direction="failDelta.direction" :tone="tone(failDelta, 'down')" :compare="compareLabel"
        :spark="sparks.failures" spark-color="var(--qd-bad-mark)"
      >
        {{ formatCount(current?.failures) }} failed · {{ formatCount(current?.nxdomain) }} NXDOMAIN
      </StatCard>

      <section class="qd-card col-8 qd-rise" style="--i: 4">
        <header class="qd-card-head">
          <h2 class="qd-card-title">Query traffic</h2>
          <span class="qd-card-sub">queries per {{ rateUnit.name }}, by where the answer came from</span>
        </header>
        <div class="qd-card-body">
          <div v-if="loading" class="qd-skeleton" style="height: 250px" />
          <TimeChart
            v-else kind="area" label="Query traffic by answer source" :times="times" :bucket-seconds="frame.width"
            :series="trafficSeries" :format="formatRateValue" total-label="Total" :note="trafficNote" :height="236"
          />
        </div>
      </section>

      <section class="qd-card col-4 qd-rise" style="--i: 5">
        <header class="qd-card-head">
          <h2 class="qd-card-title">Answer sources</h2>
          <span class="qd-card-sub">{{ formatCount(sources.total) }} queries</span>
        </header>
        <div class="qd-card-body">
          <SegmentBar :segments="sources.rows" :format="formatInt" />
          <table class="sources">
            <thead><tr><th>Source</th><th>Queries</th><th>Share</th><th>Avg time</th></tr></thead>
            <tbody>
              <tr v-for="row in sources.rows" :key="row.key">
                <td>
                  <RouterLink :to="{ path: '/queries', query: { ...windowQuery, source: row.key } }" class="source-link" :title="row.hint">
                    <span class="qd-swatch" :style="{ background: row.color }" />{{ row.label }}
                  </RouterLink>
                </td>
                <td class="num">{{ formatCount(row.value) }}</td>
                <td class="num">{{ sources.total ? formatPercent(row.value / sources.total) : '—' }}</td>
                <td class="num">{{ row.value && row.latency !== undefined ? formatMs(row.latency) : '—' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <footer v-if="cache" class="qd-card-foot cache">
          <div class="cache-line">
            <span>Resolver cache</span>
            <span class="num">{{ formatInt(cache.entries) }} / {{ formatCount(cache.max) }} entries</span>
          </div>
          <div class="meter"><span :style="{ width: Math.min(100, cache.entries / Math.max(1, cache.max) * 100) + '%' }" /></div>
          <div class="cache-line dim">
            <span>{{ Number.isNaN(lifetimeHit) ? 'No lookups yet' : formatPercent(lifetimeHit) + ' hit rate since restart' }}</span>
            <span class="num">{{ formatCount(cache.evictions) }} removed</span>
          </div>
        </footer>
      </section>

      <section class="qd-card col-6 qd-rise" style="--i: 6">
        <header class="qd-card-head">
          <h2 class="qd-card-title">Response time</h2>
          <span class="qd-card-sub">percentiles, logarithmic scale</span>
        </header>
        <div class="qd-card-body">
          <div v-if="loading" class="qd-skeleton" style="height: 220px" />
          <TimeChart
            v-else kind="line" log label="Response time percentiles" :times="times" :bucket-seconds="frame.width"
            :series="latencySeries" :format="formatMs" :axis-format="formatMsShort" :height="204"
          />
        </div>
      </section>

      <section class="qd-card col-6 qd-rise" style="--i: 7">
        <header class="qd-card-head">
          <h2 class="qd-card-title">Errors</h2>
          <span class="qd-card-sub">responses that were not NOERROR</span>
          <div class="qd-card-tools">
            <RouterLink :to="{ path: '/queries', query: { ...windowQuery, rcode: '!NOERROR' } }" class="qd-link small">View in logs</RouterLink>
          </div>
        </header>
        <div class="qd-card-body">
          <div v-if="loading" class="qd-skeleton" style="height: 220px" />
          <TimeChart
            v-else kind="bar" label="Error responses over time" :times="errorTimes" :bucket-seconds="overview?.bucket_seconds ?? 60"
            :series="errorSeries" :format="formatCount" total-label="Total" :height="204" empty-text="No errors in this range"
          />
        </div>
      </section>

      <section class="qd-card col-4 md-half qd-rise" style="--i: 8">
        <header class="qd-card-head">
          <h2 class="qd-card-title">Top queried names</h2>
          <span v-if="tops" class="qd-card-sub">{{ formatCount(tops.unique_domains) }} distinct</span>
          <RouterLink v-if="coverageLabel" to="/settings/storage" class="qd-chip partial" title="The query log does not reach back over the whole range. Charts and totals do.">{{ coverageLabel }}</RouterLink>
        </header>
        <div class="qd-card-body" :class="{ 'qd-stale': topsQuery.isPlaceholderData.value }">
          <div v-if="!tops" class="qd-skeleton" style="height: 250px" />
          <BarList v-else :items="domainItems" :format="formatCount" :total="tops.queries" />
        </div>
      </section>
      <section class="qd-card col-4 md-half qd-rise" style="--i: 9">
        <header class="qd-card-head">
          <h2 class="qd-card-title">Top clients</h2>
          <span v-if="tops" class="qd-card-sub">{{ formatCount(tops.unique_clients) }} distinct</span>
          <RouterLink v-if="coverageLabel" to="/settings/storage" class="qd-chip partial" title="The query log does not reach back over the whole range. Charts and totals do.">{{ coverageLabel }}</RouterLink>
        </header>
        <div class="qd-card-body" :class="{ 'qd-stale': topsQuery.isPlaceholderData.value }">
          <div v-if="!tops" class="qd-skeleton" style="height: 250px" />
          <BarList v-else :items="clientItems" :format="formatCount" :total="tops.queries" color="var(--qd-upstream)" />
        </div>
      </section>
      <section class="qd-card col-4 qd-rise" style="--i: 10">
        <header class="qd-card-head">
          <h2 class="qd-card-title">Failing lookups</h2>
          <span class="qd-card-sub">names that most often get an error</span>
        </header>
        <div class="qd-card-body" :class="{ 'qd-stale': topsQuery.isPlaceholderData.value }">
          <div v-if="!tops" class="qd-skeleton" style="height: 250px" />
          <BarList v-else :items="problemItems" :format="formatCount" color="var(--qd-bad-mark)" empty-text="No failing lookups in this range" />
        </div>
      </section>

      <section class="qd-card col-6 qd-rise" style="--i: 11">
        <header class="qd-card-head">
          <h2 class="qd-card-title">Upstream resolvers</h2>
          <span class="qd-card-sub">since restart</span>
          <div class="qd-card-tools"><RouterLink to="/settings/upstreams" class="qd-link small">Manage</RouterLink></div>
        </header>
        <div class="qd-card-body flush">
          <div class="qd-table-wrap">
            <table class="qd-table">
              <thead><tr><th>Resolver</th><th>Status</th><th class="right">Requests</th><th class="right">Errors</th><th class="right">Avg time</th></tr></thead>
              <tbody>
                <tr v-for="upstream in upstreams" :key="upstream.address">
                  <td class="mono">{{ upstream.address }}</td>
                  <td>
                    <span class="qd-chip" :class="statusTone[upstream.status]" :title="upstream.last_error ? upstream.last_error + ' (' + formatAgo(upstream.last_error_at) + ')' : undefined">
                      <span class="dot" />{{ statusLabel[upstream.status] }}
                    </span>
                  </td>
                  <td class="right num">{{ formatCount(upstream.requests) }}</td>
                  <td class="right num">
                    {{ formatCount(upstream.errors) }}
                    <span v-if="upstream.requests" class="dim">({{ formatPercent(upstream.errors / upstream.requests) }})</span>
                  </td>
                  <td class="right num">{{ upstream.requests ? formatMs(upstream.avg_latency_ms) : '—' }}</td>
                </tr>
                <tr v-if="!upstreams.length"><td colspan="5" class="dim">No upstream resolvers configured.</td></tr>
              </tbody>
            </table>
          </div>
        </div>
      </section>
      <section class="qd-card col-3 lg-half qd-rise" style="--i: 12">
        <header class="qd-card-head"><h2 class="qd-card-title">Query types</h2></header>
        <div class="qd-card-body" :class="{ 'qd-stale': topsQuery.isPlaceholderData.value }">
          <div v-if="!tops" class="qd-skeleton" style="height: 120px" />
          <BarList v-else :items="typeItems" :format="formatCount" :total="tops.queries" color="var(--qd-p99)" />
        </div>
      </section>
      <section class="qd-card col-3 lg-half qd-rise" style="--i: 13">
        <header class="qd-card-head"><h2 class="qd-card-title">Response codes</h2></header>
        <div class="qd-card-body" :class="{ 'qd-stale': topsQuery.isPlaceholderData.value }">
          <div v-if="!tops" class="qd-skeleton" style="height: 120px" />
          <BarList v-else :items="rcodeItems" :format="formatCount" :total="tops.queries" color="var(--qd-p99)" />
        </div>
      </section>
    </div>

    <p class="footnote">{{ footnote }}</p>
  </div>
</template>

<style scoped>
.partial { margin-left: auto; text-decoration: none; font-weight: 500; }
.partial:hover { border-color: var(--qd-border-strong); color: var(--qd-text); }
.alerts { display: flex; flex-direction: column; gap: 8px; position: relative; }
.alerts:empty { display: none; }
.alert {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 14px;
  border-radius: var(--qd-radius);
  border: 1px solid transparent;
  width: 100%;
}
.alert.warn { background: var(--qd-warn-soft); border-color: color-mix(in srgb, var(--qd-warn-mark) 35%, transparent); }
.alert.bad { background: var(--qd-bad-soft); border-color: color-mix(in srgb, var(--qd-bad-mark) 35%, transparent); }
.alert-icon { width: 20px; height: 20px; flex: none; }
.alert.warn .alert-icon { color: var(--qd-warn); }
.alert.bad .alert-icon { color: var(--qd-bad); }
.alert-text { flex: 1; min-width: 0; display: flex; flex-direction: column; font-size: 12.5px; color: var(--qd-text-2); }
.alert-text strong { font-size: 13.5px; color: var(--qd-text); }
.alert-text span { overflow: hidden; text-overflow: ellipsis; }
.hint { margin-top: 8px; padding: 6px 10px; border-radius: 6px; background: var(--qd-sunken); border: 1px solid var(--qd-border); color: var(--qd-text-2); }
.small { font-size: 12px; }
.flush { padding: 6px 0 4px; }
.flush .qd-table th { background: transparent; }
.flush .qd-table th:first-child, .flush .qd-table td:first-child { padding-left: 16px; }
.flush .qd-table th:last-child, .flush .qd-table td:last-child { padding-right: 16px; }

.sources { width: 100%; margin-top: 14px; border-collapse: collapse; font-size: 13px; }
.sources th { font-size: 11px; font-weight: 600; letter-spacing: .05em; text-transform: uppercase; color: var(--qd-muted); text-align: right; padding: 0 0 6px 8px; }
.sources th:first-child { text-align: left; padding-left: 0; }
.sources td { padding: 6px 0 6px 8px; text-align: right; border-top: 1px solid var(--qd-border); color: var(--qd-text); }
.sources td:first-child { text-align: left; padding-left: 0; }
.source-link { display: inline-flex; align-items: center; gap: 8px; color: var(--qd-text); text-decoration: none; border-radius: 4px; }
.source-link:hover { text-decoration: underline; text-underline-offset: 3px; }
.cache { display: flex; flex-direction: column; gap: 6px; }
.cache-line { display: flex; justify-content: space-between; gap: 8px; color: var(--qd-text-2); }
.cache-line.dim { color: var(--qd-muted); }
.meter { height: 6px; border-radius: 99px; background: var(--qd-hover); overflow: hidden; }
.meter span { display: block; height: 100%; min-width: 2px; border-radius: 99px; background: var(--qd-cache); transition: width .5s var(--qd-ease); }
.footnote { margin: 0; font-size: 12px; color: var(--qd-dim); }
@media (max-width: 720px) {
  .alert { flex-wrap: wrap; }
  .qd-card-sub { display: none; }
}
</style>
