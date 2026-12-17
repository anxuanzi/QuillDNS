<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { useQuery, useQueryCache } from '@pinia/colada'
import { useToast } from '@nuxt/ui/composables'
import { api, errorMessage } from '../../lib/api'
import { confirm } from '../../lib/confirm'
import { formatAgo, formatBytes, formatCount, formatDateTime, formatDuration, formatInt, formatMs, formatPercent, formatVersion } from '../../lib/format'
import { useAutoRefresh } from '../../lib/live'
import { useResolver, useSession, useSystem } from '../../lib/shared'

const route = useRoute()
const router = useRouter()
const toast = useToast()
const cache = useQueryCache()

const SECTIONS = [
  { value: 'upstreams', label: 'Upstream resolvers', icon: 'i-lucide-server' },
  { value: 'cache', label: 'Resolver cache', icon: 'i-lucide-database-zap' },
  { value: 'access', label: 'Access', icon: 'i-lucide-shield' },
  { value: 'storage', label: 'Query log storage', icon: 'i-lucide-hard-drive' },
  { value: 'about', label: 'About', icon: 'i-lucide-info' }
]
const section = computed(() => SECTIONS.some(item => item.value === route.params.section) ? String(route.params.section) : 'upstreams')

const { data: resolver, refetch: refetchResolver } = useResolver()
const { data: system, refetch: refetchSystem } = useSystem()
const { data: session } = useSession()
const upstreamQuery = useQuery({ key: ['upstreams'], query: api.upstreams })
useAutoRefresh(() => Promise.all([refetchResolver(), refetchSystem()]))

// ---- Upstreams -----------------------------------------------------------------

const PRESETS = [
  { name: 'Cloudflare', addresses: ['1.1.1.1:53', '1.0.0.1:53'] },
  { name: 'Google', addresses: ['8.8.8.8:53', '8.8.4.4:53'] },
  { name: 'Quad9', addresses: ['9.9.9.9:53', '149.112.112.112:53'] }
]
const draft = ref<string[]>([])
const saved = computed(() => upstreamQuery.data.value?.data ?? [])
watch(saved, list => { draft.value = [...list] }, { immediate: true })
const cleaned = computed(() => draft.value.map(address => address.trim()).filter(Boolean))
const dirty = computed(() => JSON.stringify(cleaned.value) !== JSON.stringify(saved.value))

// Accept a bare IP and add the DNS port, the way people type resolvers.
function normalize(address: string): string {
  const value = address.trim()
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(value)) return value + ':53'
  if (/^[0-9a-f:]+$/i.test(value) && value.includes(':') && !value.startsWith('[')) return '[' + value + ']:53'
  if (/^\[[0-9a-f:]+\]$/i.test(value)) return value + ':53'
  return value
}
const valid = (address: string) => /^(\d{1,3}(\.\d{1,3}){3}|\[[0-9a-f:]+\]):\d{1,5}$/i.test(normalize(address))
const problems = computed(() => {
  if (!cleaned.value.length) return 'At least one upstream resolver is required.'
  if (cleaned.value.length > 8) return 'At most 8 upstream resolvers are supported.'
  if (cleaned.value.some(address => !valid(address))) return 'Use an IP address with an optional port, such as 1.1.1.1 or 10.0.0.2:5353.'
  if (new Set(cleaned.value.map(normalize)).size !== cleaned.value.length) return 'Each resolver may be listed once.'
  return ''
})
const move = (index: number, by: number) => {
  const next = [...draft.value]
  const [item] = next.splice(index, 1)
  next.splice(index + by, 0, item)
  draft.value = next
}
const addPreset = (addresses: string[]) => {
  draft.value = [...draft.value.filter(address => address.trim()), ...addresses.filter(address => !draft.value.map(normalize).includes(address))]
}
const healthOf = (address: string) => resolver.value?.upstreams.find(upstream => upstream.address === normalize(address))
const saving = ref(false)
async function saveUpstreams() {
  if (problems.value || saving.value) return
  saving.value = true
  try {
    await api.setUpstreams(cleaned.value.map(normalize))
    await Promise.all([cache.invalidateQueries({ key: ['upstreams'] }), cache.invalidateQueries({ key: ['resolver'] })])
    toast.add({ title: 'Upstream resolvers saved', description: 'The new list is already in use. No restart is needed.', icon: 'i-lucide-circle-check', color: 'success' })
  } catch (error) {
    toast.add({ title: 'Upstream resolvers were not changed', description: errorMessage(error), icon: 'i-lucide-circle-x', color: 'error', duration: 9000 })
  } finally {
    saving.value = false
  }
}
onBeforeRouteLeave(async to => {
  if (to.name === 'settings') return true
  if (dirty.value) return confirm({ title: 'Discard unsaved upstream changes?', description: 'The resolver list was edited but not saved.', confirmLabel: 'Discard changes', danger: true })
  if (retentionDirty.value) return confirm({ title: 'Discard unsaved retention changes?', description: 'The query log retention was edited but not saved.', confirmLabel: 'Discard changes', danger: true })
  return true
})
const statusLabel = { healthy: 'Healthy', failing: 'Failing', cooling: 'Cooling down' }
const statusTone = { healthy: 'good', failing: 'bad', cooling: 'warn' }

// ---- Cache ---------------------------------------------------------------------

const stats = computed(() => resolver.value?.cache)
const hitRate = computed(() => stats.value && stats.value.hits + stats.value.misses > 0 ? stats.value.hits / (stats.value.hits + stats.value.misses) : NaN)
const flushing = ref(false)
async function flush() {
  const ok = await confirm({
    title: 'Flush the resolver cache?',
    description: 'Every cached upstream answer is dropped, so the next lookup of each name goes upstream again. Local records are not affected.',
    confirmLabel: 'Flush cache'
  })
  if (!ok) return
  flushing.value = true
  try {
    const result = await api.flushCache()
    await cache.invalidateQueries({ key: ['resolver'] })
    toast.add({ title: 'Cache flushed', description: formatInt(result.flushed) + ' cached answers were dropped.', icon: 'i-lucide-eraser', color: 'success' })
  } catch (error) {
    toast.add({ title: 'The cache was not flushed', description: errorMessage(error), icon: 'i-lucide-circle-x', color: 'error' })
  } finally {
    flushing.value = false
  }
}

// ---- Storage -------------------------------------------------------------------

const log = computed(() => system.value?.query_log)
const fill = computed(() => log.value ? Math.min(1, log.value.rows / Math.max(1, log.value.max_rows)) : 0)
const coverage = computed(() => {
  const info = log.value
  if (!info?.oldest || !info.rows) return null
  const seconds = (Date.now() - new Date(info.oldest).getTime()) / 1000
  // Whichever limit binds first decides how far back the raw log reaches.
  const byRows = fill.value >= 0.97
  return { seconds, byRows, perDay: seconds > 0 ? info.rows / seconds * 86400 : 0 }
})

// Retention: how long and how much is kept. Saved values apply at once and
// take precedence over the flags and environment the server started with.
const DAY_PRESETS = [1, 7, 14, 30, 90]
const days = ref<number | undefined>()
const maxRows = ref<number | undefined>()
watch(() => [log.value?.retention_days, log.value?.max_rows] as const, ([savedDays, savedRows], previous) => {
  // Follow the server unless the reader is in the middle of an edit.
  if (days.value === undefined || days.value === previous?.[0]) days.value = savedDays
  if (maxRows.value === undefined || maxRows.value === previous?.[1]) maxRows.value = savedRows
}, { immediate: true })
const retentionDirty = computed(() => !!log.value && (days.value !== log.value.retention_days || maxRows.value !== log.value.max_rows))
const retentionProblem = computed(() => {
  const limits = log.value?.limits
  if (!limits) return ''
  if (!Number.isInteger(days.value) || days.value! < limits.min_days || days.value! > limits.max_days) return 'Keep queries for ' + limits.min_days + ' to ' + limits.max_days + ' days.'
  if (!Number.isInteger(maxRows.value) || maxRows.value! < limits.min_rows || maxRows.value! > limits.max_rows) return 'The row limit must be between ' + formatInt(limits.min_rows) + ' and ' + formatInt(limits.max_rows) + '.'
  return ''
})
// Measured on this log when it holds enough rows to be representative.
// The file keeps pages freed by retention for reuse, so the size on disk says
// little about what a row costs; the pages actually in use do.
const bytesPerRow = computed(() => log.value && log.value.rows >= 10_000 && log.value.data_bytes ? log.value.data_bytes / log.value.rows : 210)
const freeBytes = computed(() => log.value ? Math.max(0, log.value.size_bytes - log.value.data_bytes) : 0)
// Lowering a limit removes what is beyond it as soon as it is saved.
const retentionRemoves = computed(() => {
  const info = log.value
  if (!info || !retentionDirty.value || retentionProblem.value) return false
  const tooMany = maxRows.value! < info.rows
  const tooOld = !!info.oldest && Date.now() - new Date(info.oldest).getTime() > days.value! * 86_400_000
  return tooMany || tooOld
})
const discardRetention = () => { days.value = log.value?.retention_days; maxRows.value = log.value?.max_rows }
const savingRetention = ref(false)
async function applyRetention(action: () => Promise<unknown>, done: string) {
  if (savingRetention.value) return
  savingRetention.value = true
  try {
    await action()
    days.value = maxRows.value = undefined
    await cache.invalidateQueries({ key: ['system'] })
    toast.add({ title: done, description: 'Queries beyond the limits are removed now, and from here on every hour.', icon: 'i-lucide-circle-check', color: 'success' })
    // Removal runs in the background; show its effect without a manual refresh.
    window.setTimeout(() => { void refetchSystem() }, 1500)
  } catch (error) {
    toast.add({ title: 'Retention was not changed', description: errorMessage(error), icon: 'i-lucide-circle-x', color: 'error', duration: 9000 })
  } finally {
    savingRetention.value = false
  }
}
const saveRetention = () => {
  if (!retentionDirty.value || retentionProblem.value) return
  return applyRetention(() => api.setRetention({ retention_days: days.value!, max_rows: maxRows.value! }), 'Retention saved')
}
const resetRetention = () => applyRetention(api.resetRetention, 'Startup retention restored')

// Clearing: remove logged queries now, on request.
const PURGE_SCOPES = [
  { label: 'Older than 1 day', value: '1' },
  { label: 'Older than 7 days', value: '7' },
  { label: 'Older than 30 days', value: '30' },
  { label: 'Older than 90 days', value: '90' },
  { label: 'Everything', value: 'all' }
]
const purgeScope = ref('7')
const purgeStatistics = ref(false)
const purging = ref(false)
async function purge() {
  const all = purgeScope.value === 'all'
  const age = Number(purgeScope.value)
  const span = all ? '' : age === 1 ? '1 day' : age + ' days'
  const ok = await confirm({
    title: all ? 'Clear the whole query log?' : 'Remove queries older than ' + span + '?',
    description: (all
      ? 'All ' + formatInt(log.value?.rows ?? 0) + ' logged queries are removed.'
      : 'Every logged query older than ' + span + ' is removed.') +
      (purgeStatistics.value ? ' Dashboard statistics for the same period are reset too.' : ' Dashboard charts and totals are kept.') +
      ' DNS records and settings are not affected. This cannot be undone.',
    confirmLabel: all ? 'Clear query log' : 'Remove queries',
    danger: true
  })
  if (!ok) return
  purging.value = true
  try {
    const result = await api.purgeQueries(all ? { all: true, statistics: purgeStatistics.value } : { older_than_days: age, statistics: purgeStatistics.value })
    await Promise.all([cache.invalidateQueries({ key: ['system'] }), cache.invalidateQueries({ key: ['overview'] }), cache.invalidateQueries({ key: ['tops'] })])
    const freed = result.compacted ? ' The freed disk space was returned to the system.' : result.deleted ? ' The freed space is reused by new queries.' : ''
    toast.add(result.deleted || result.statistics_cleared
      ? { title: 'Removed ' + formatInt(result.deleted) + (result.deleted === 1 ? ' query' : ' queries'), description: (result.statistics_cleared ? 'Dashboard statistics were reset.' : 'Dashboard statistics were kept.') + freed, icon: 'i-lucide-trash-2', color: 'success' }
      : { title: 'Nothing to remove', description: 'No logged query is older than ' + span + '.', icon: 'i-lucide-circle-check', color: 'neutral' })
  } catch (error) {
    toast.add({ title: 'The query log was not cleared', description: errorMessage(error), icon: 'i-lucide-circle-x', color: 'error', duration: 9000 })
  } finally {
    purging.value = false
  }
}

async function signOut() {
  try {
    await api.logout()
    window.location.assign('/')
  } catch (error) {
    toast.add({ title: 'Could not sign out', description: errorMessage(error), icon: 'i-lucide-circle-x', color: 'error' })
  }
}
</script>

<template>
  <div class="qd-page settings">
    <nav class="sections" aria-label="Settings sections">
      <RouterLink
        v-for="item in SECTIONS" :key="item.value" :to="'/settings/' + item.value" class="section-link"
        :class="{ active: section === item.value }" :aria-current="section === item.value ? 'page' : undefined"
      ><UIcon :name="item.icon" />{{ item.label }}</RouterLink>
    </nav>

    <Transition name="page" mode="out-in">
      <div :key="section" class="pane">
        <template v-if="section === 'upstreams'">
          <section class="qd-card">
            <header class="pane-head">
              <h2>Upstream resolvers</h2>
              <p>Names without a local record are forwarded to these servers, in order. A failing resolver is skipped for a while and retried automatically.</p>
            </header>
            <form class="upstreams" @submit.prevent="saveUpstreams">
              <TransitionGroup name="list" tag="ol" class="upstream-list">
                <li v-for="(address, index) in draft" :key="index" class="upstream">
                  <span class="order num">{{ index + 1 }}</span>
                  <UInput
                    v-model="draft[index]" class="address mono" placeholder="1.1.1.1:53" :aria-label="'Upstream resolver ' + (index + 1)"
                    autocomplete="off" spellcheck="false" :color="address.trim() && !valid(address) ? 'error' : undefined" :highlight="!!address.trim() && !valid(address)"
                  />
                  <span class="health">
                    <template v-if="healthOf(address)">
                      <span class="qd-chip" :class="statusTone[healthOf(address)!.status]" :title="healthOf(address)!.last_error"><span class="dot" />{{ statusLabel[healthOf(address)!.status] }}</span>
                      <span class="dim num health-detail">{{ healthOf(address)!.requests ? formatMs(healthOf(address)!.avg_latency_ms) + ' avg · ' + formatCount(healthOf(address)!.requests) + ' requests' : 'not used yet' }}</span>
                    </template>
                    <span v-else-if="address.trim()" class="qd-chip">Not saved</span>
                  </span>
                  <span class="row-actions">
                    <UButton type="button" color="neutral" variant="ghost" size="sm" icon="i-lucide-arrow-up" :disabled="index === 0" aria-label="Move up" @click="move(index, -1)" />
                    <UButton type="button" color="neutral" variant="ghost" size="sm" icon="i-lucide-arrow-down" :disabled="index === draft.length - 1" aria-label="Move down" @click="move(index, 1)" />
                    <UButton type="button" color="neutral" variant="ghost" size="sm" icon="i-lucide-trash-2" :disabled="draft.length === 1" aria-label="Remove resolver" @click="draft.splice(index, 1)" />
                  </span>
                </li>
              </TransitionGroup>
              <div class="add-row">
                <UButton type="button" color="neutral" variant="outline" size="sm" icon="i-lucide-plus" :disabled="draft.length >= 8" @click="draft.push('')">Add resolver</UButton>
                <span class="dim">or add</span>
                <UButton v-for="preset in PRESETS" :key="preset.name" type="button" color="neutral" variant="ghost" size="sm" :disabled="draft.length >= 8" @click="addPreset(preset.addresses)">{{ preset.name }}</UButton>
              </div>
              <footer class="save-bar" :class="{ dirty }">
                <span v-if="dirty && problems" class="problem"><UIcon name="i-lucide-circle-alert" />{{ problems }}</span>
                <span v-else-if="dirty" class="muted">Unsaved changes. Saving takes effect immediately, without a restart.</span>
                <span v-else class="dim">Saved. Changes apply immediately, without a restart.</span>
                <div class="save-actions">
                  <UButton type="button" color="neutral" variant="ghost" :disabled="!dirty" @click="draft = [...saved]">Discard</UButton>
                  <UButton type="submit" :loading="saving" :disabled="!dirty || !!problems">Save upstreams</UButton>
                </div>
              </footer>
            </form>
          </section>
        </template>

        <template v-else-if="section === 'cache'">
          <section class="qd-card">
            <header class="pane-head">
              <h2>Resolver cache</h2>
              <p>Upstream answers are kept in memory for their TTL (at most 5 minutes; 60 seconds for "no such name"), so repeated lookups do not leave the server. Local records are never cached, so edits apply instantly.</p>
            </header>
            <div class="tiles">
              <div class="tile"><span class="qd-label">Entries</span><strong class="num">{{ formatInt(stats?.entries) }}</strong><span class="dim">of {{ formatCount(stats?.max) }} slots</span></div>
              <div class="tile"><span class="qd-label">Hit rate</span><strong class="num">{{ Number.isNaN(hitRate) ? '—' : formatPercent(hitRate) }}</strong><span class="dim">since restart</span></div>
              <div class="tile"><span class="qd-label">Hits</span><strong class="num">{{ formatCount(stats?.hits) }}</strong><span class="dim">{{ formatCount(stats?.misses) }} misses</span></div>
              <div class="tile"><span class="qd-label">Removed</span><strong class="num">{{ formatCount(stats?.evictions) }}</strong><span class="dim">expired, flushed or evicted</span></div>
            </div>
            <footer class="save-bar">
              <span class="muted">Flush after changing a record on an upstream server that clients must see right away.</span>
              <UButton color="neutral" variant="outline" icon="i-lucide-eraser" :loading="flushing" @click="flush">Flush cache</UButton>
            </footer>
          </section>
        </template>

        <template v-else-if="section === 'access'">
          <section class="qd-card">
            <header class="pane-head">
              <h2>Access</h2>
              <p>Who may open this console, and which clients may send DNS queries. These are set when the server starts; change them with flags or environment variables.</p>
            </header>
            <dl class="props">
              <div>
                <dt>Console sign-in</dt>
                <dd>
                  <template v-if="system?.runtime.auth_mode === 'oidc'"><span class="qd-chip good"><span class="dot" />Single sign-on (OIDC)</span></template>
                  <template v-else-if="system?.runtime.auth_mode === 'password'"><span class="qd-chip good"><span class="dot" />Password</span><UButton v-if="session?.authenticated" color="neutral" variant="outline" size="xs" icon="i-lucide-log-out" @click="signOut">Sign out</UButton></template>
                  <template v-else><span class="qd-chip warn"><span class="dot" />No sign-in</span><span class="muted">Anyone who can reach this address can manage it. Set QUILLDNS_PASSWORD to require a password.</span></template>
                </dd>
              </div>
              <div v-if="session?.authenticated && (session.email || session.subject)">
                <dt>Signed in as</dt>
                <dd>{{ session.email ?? session.subject }}<UButton v-if="session.mode !== 'local'" color="neutral" variant="outline" size="xs" icon="i-lucide-log-out" @click="signOut">Sign out</UButton></dd>
              </div>
              <div><dt>Console address</dt><dd class="mono">{{ system?.runtime.http_listen }}</dd></div>
              <div><dt>DNS listener</dt><dd class="mono">{{ system?.runtime.dns_listen }} <span class="dim">UDP and TCP</span></dd></div>
              <div>
                <dt>Allowed client networks</dt>
                <dd class="wrap">
                  <span v-for="network in system?.runtime.allow_networks ?? []" :key="network" class="qd-chip mono">{{ network }}</span>
                  <span v-if="!system?.runtime.allow_networks?.length" class="muted">Any network</span>
                </dd>
              </div>
            </dl>
            <footer class="qd-card-foot">Queries from other networks are refused. Set <code class="mono">QUILLDNS_ALLOW_NETWORKS</code> to change the list.</footer>
          </section>
        </template>

        <template v-else-if="section === 'storage'">
          <section class="qd-card">
            <header class="pane-head">
              <h2>Query log storage</h2>
              <p>Every query is written to a local SQLite file for the log and the rankings. Dashboard charts and totals come from per-minute statistics that are kept for 90 days, whatever happens to the rows below.</p>
            </header>
            <div v-if="log && !log.persistent" class="note warn"><UIcon name="i-lucide-triangle-alert" />Query history is held in memory only and is lost on restart.</div>
            <div v-if="log" class="budget">
              <div class="budget-line"><span><strong class="num">{{ formatInt(log.rows) }}</strong> of {{ formatInt(log.max_rows) }} rows</span><span class="num muted">{{ formatPercent(fill, 0) }}</span></div>
              <div class="meter"><span :class="{ full: fill >= 0.97 }" :style="{ width: fill * 100 + '%' }" /></div>
            </div>
            <dl class="props">
              <div><dt>Oldest query kept</dt><dd>{{ log?.oldest ? formatDateTime(log.oldest) + ' (' + formatAgo(log.oldest) + ')' : 'none yet' }}</dd></div>
              <div>
                <dt>Size on disk</dt>
                <dd><span class="num">{{ formatBytes(log?.size_bytes ?? 0) }}</span><span v-if="log && freeBytes > log.size_bytes * 0.2 && freeBytes > 8_000_000" class="muted">of which {{ formatBytes(freeBytes) }} is free space that new queries reuse</span></dd>
              </div>
              <div><dt>Data directory</dt><dd class="mono">{{ system?.runtime.data_path }}</dd></div>
            </dl>
            <footer v-if="coverage" class="qd-card-foot">
              <template v-if="coverage.byRows">
                The row limit is reached, so the log goes back only <strong>{{ formatDuration(coverage.seconds) }}</strong> at the current rate of about {{ formatCount(coverage.perDay) }} queries a day.
                Keeping {{ log?.retention_days }} days needs a row limit of about {{ formatCount(Math.min(log?.limits.max_rows ?? Infinity, coverage.perDay * (log?.retention_days ?? 7))) }}<template v-if="coverage.perDay * (log?.retention_days ?? 7) > (log?.limits.max_rows ?? Infinity)"> (the maximum)</template>.
              </template>
              <template v-else>The log currently goes back {{ formatDuration(coverage.seconds) }}.</template>
            </footer>
          </section>

          <section class="qd-card">
            <header class="pane-head">
              <h2>Retention</h2>
              <p>Logged queries are removed automatically once they are older than the retention period, or once the log holds more rows than the limit, whichever comes first. The check runs every hour.</p>
            </header>
            <form @submit.prevent="saveRetention">
              <div class="fields">
                <div class="field">
                  <label for="retention-days">Keep queries for</label>
                  <div class="control">
                    <UInput id="retention-days" v-model.number="days" type="number" class="short num" :min="log?.limits.min_days" :max="log?.limits.max_days" step="1" />
                    <span class="muted">days</span>
                    <span class="presets" role="group" aria-label="Retention presets">
                      <button v-for="preset in DAY_PRESETS" :key="preset" type="button" class="preset" :aria-pressed="days === preset" @click="days = preset">{{ preset }}d</button>
                    </span>
                  </div>
                </div>
                <div class="field">
                  <label for="retention-rows">Row limit</label>
                  <div class="control">
                    <UInput id="retention-rows" v-model.number="maxRows" type="number" class="medium num" :min="log?.limits.min_rows" :max="log?.limits.max_rows" step="1000" />
                    <span v-if="maxRows && !retentionProblem" class="muted">{{ formatInt(maxRows) }} rows, which keeps the log under about {{ formatBytes(maxRows * bytesPerRow) }} on disk</span>
                    <span v-else class="muted">rows</span>
                  </div>
                </div>
                <div class="field">
                  <span class="field-label">Source</span>
                  <div class="control">
                    <template v-if="log?.retention_source === 'console'">
                      <span class="qd-chip accent">Set here</span>
                      <span class="muted">Overrides the startup configuration ({{ log.startup.retention_days }} days, {{ formatInt(log.startup.max_rows) }} rows).</span>
                    </template>
                    <template v-else>
                      <span class="muted">Startup configuration (<code class="mono">QUILLDNS_LOG_RETENTION_DAYS</code>, <code class="mono">QUILLDNS_LOG_MAX_ROWS</code>). Saving here overrides it.</span>
                    </template>
                  </div>
                </div>
              </div>
              <footer class="save-bar" :class="{ dirty: retentionDirty }">
                <span v-if="retentionDirty && retentionProblem" class="problem"><UIcon name="i-lucide-circle-alert" />{{ retentionProblem }}</span>
                <span v-else-if="retentionRemoves" class="problem warn"><UIcon name="i-lucide-triangle-alert" />Saving removes the queries beyond the new limits right away.</span>
                <span v-else-if="retentionDirty" class="muted">Unsaved changes. Saving takes effect immediately, without a restart.</span>
                <span v-else class="dim">Dashboard charts and totals are kept for 90 days regardless.</span>
                <div class="save-actions">
                  <UButton v-if="log?.retention_source === 'console' && !retentionDirty" type="button" color="neutral" variant="ghost" :loading="savingRetention" @click="resetRetention">Use startup configuration</UButton>
                  <UButton type="button" color="neutral" variant="ghost" :disabled="!retentionDirty" @click="discardRetention">Discard</UButton>
                  <UButton type="submit" :loading="savingRetention" :disabled="!retentionDirty || !!retentionProblem">Save retention</UButton>
                </div>
              </footer>
            </form>
          </section>

          <section class="qd-card">
            <header class="pane-head">
              <h2>Clear the query log</h2>
              <p>Remove logged queries now instead of waiting for retention. DNS records, settings and the resolver cache are not affected.</p>
            </header>
            <div class="fields">
              <div class="field">
                <label for="purge-scope">Remove</label>
                <div class="control">
                  <USelect id="purge-scope" v-model="purgeScope" :items="PURGE_SCOPES" class="medium" aria-label="Queries to remove" />
                </div>
              </div>
              <div class="field">
                <span class="field-label">Statistics</span>
                <div class="control">
                  <label class="tick"><input v-model="purgeStatistics" type="checkbox">Also reset dashboard charts and totals for the same period</label>
                </div>
              </div>
            </div>
            <footer class="save-bar">
              <span class="muted">{{ purgeScope === 'all' ? 'Removes all ' + formatInt(log?.rows ?? 0) + ' logged queries.' : 'Newer queries stay searchable.' }} This cannot be undone.</span>
              <UButton color="error" variant="outline" icon="i-lucide-trash-2" :loading="purging" :disabled="!log?.persistent" @click="purge">Clear log…</UButton>
            </footer>
          </section>
        </template>

        <template v-else>
          <section class="qd-card">
            <header class="pane-head">
              <h2>About this instance</h2>
              <p>QuillDNS answers the names you define and forwards everything else.</p>
            </header>
            <dl class="props">
              <div><dt>Version</dt><dd class="mono">{{ system ? formatVersion(system.version) : '—' }}</dd></div>
              <div><dt>Running since</dt><dd>{{ system ? formatDateTime(system.started_at) + ' (' + formatDuration(system.uptime_seconds) + ')' : '—' }}</dd></div>
              <div><dt>Local records</dt><dd class="num">{{ formatInt(system?.records) }}</dd></div>
              <div><dt>Go runtime</dt><dd class="mono">{{ system?.go_version }}</dd></div>
              <div>
                <dt>Monitoring</dt>
                <dd class="wrap">
                  <a href="/metrics" target="_blank" rel="noopener" class="qd-link">Prometheus metrics</a>
                  <a href="/api/v1/health" target="_blank" rel="noopener" class="qd-link">Health check</a>
                </dd>
              </div>
            </dl>
          </section>
        </template>
      </div>
    </Transition>
  </div>
</template>

<style scoped>
.settings { display: grid; grid-template-columns: 220px minmax(0, 1fr); gap: 20px; align-items: start; max-width: 1180px; }
.sections { position: sticky; top: calc(var(--qd-topbar-height) + 20px); display: flex; flex-direction: column; gap: 2px; }
.section-link { display: flex; align-items: center; gap: 10px; height: 36px; padding: 0 10px; border-radius: 8px; color: var(--qd-muted); font-size: 13.5px; font-weight: 500; text-decoration: none; white-space: nowrap; transition: background-color .14s, color .14s; }
.section-link:hover { background: var(--qd-hover); color: var(--qd-text); }
.section-link.active { background: var(--qd-panel); color: var(--qd-text); font-weight: 600; box-shadow: var(--qd-shadow); outline: 1px solid var(--qd-border); }
.section-link :deep(.iconify) { width: 16px; height: 16px; flex: none; }
.pane { min-width: 0; display: flex; flex-direction: column; gap: 16px; }
.pane-head { padding: 18px 20px 14px; border-bottom: 1px solid var(--qd-border); }
.pane-head h2 { margin: 0 0 4px; font-size: 15px; font-weight: 650; letter-spacing: -.01em; }
.pane-head p { margin: 0; font-size: 13px; color: var(--qd-muted); max-width: 720px; }

.upstream-list { list-style: none; margin: 0; padding: 14px 20px 0; display: flex; flex-direction: column; gap: 8px; position: relative; }
.upstream { display: flex; align-items: center; gap: 10px; width: 100%; }
.order { width: 22px; height: 22px; border-radius: 99px; display: grid; place-items: center; flex: none; background: var(--qd-hover); color: var(--qd-muted); font-size: 11px; font-weight: 600; }
.address { width: 220px; flex: none; }
.health { flex: 1; min-width: 0; display: flex; align-items: center; gap: 10px; font-size: 12px; white-space: nowrap; overflow: hidden; }
.row-actions { display: flex; gap: 2px; flex: none; }
.add-row { display: flex; align-items: center; gap: 8px; padding: 14px 20px 18px; font-size: 12.5px; flex-wrap: wrap; }
.save-bar { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 20px; border-top: 1px solid var(--qd-border); font-size: 12.5px; flex-wrap: wrap; border-radius: 0 0 var(--qd-radius) var(--qd-radius); transition: background-color .2s; }
.save-bar.dirty { background: var(--qd-accent-soft); }
.save-actions { display: flex; gap: 8px; margin-left: auto; }
.problem { display: inline-flex; align-items: center; gap: 6px; color: var(--qd-bad); font-weight: 500; }

.tiles { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 1px; background: var(--qd-border); }
.tile { background: var(--qd-panel); padding: 16px 20px; display: flex; flex-direction: column; gap: 2px; font-size: 12px; }
.tile strong { font-size: 24px; font-weight: 650; letter-spacing: -.02em; color: var(--qd-text); line-height: 1.25; }

.props { margin: 0; padding: 6px 20px; }
.props div { display: grid; grid-template-columns: 220px minmax(0, 1fr); gap: 16px; padding: 11px 0; border-bottom: 1px solid var(--qd-border); font-size: 13px; align-items: center; }
.props div:last-child { border-bottom: 0; }
.props dt { color: var(--qd-muted); }
.props dd { margin: 0; color: var(--qd-text); display: flex; align-items: center; gap: 10px; min-width: 0; flex-wrap: wrap; }
.props dd.wrap { gap: 6px 12px; }
.props code { font-size: 11.5px; }
.fields { padding: 6px 20px; }
.field { display: grid; grid-template-columns: 220px minmax(0, 1fr); gap: 16px; padding: 11px 0; border-bottom: 1px solid var(--qd-border); font-size: 13px; align-items: center; }
.field:last-child { border-bottom: 0; }
.field > label, .field-label { color: var(--qd-muted); }
.control { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; min-width: 0; }
.control code { font-size: 11.5px; }
.short { width: 92px; }
.medium, .control :deep(.medium) { width: 176px; }
.presets { display: inline-flex; gap: 2px; padding: 2px; border-radius: 8px; background: var(--qd-sunken); border: 1px solid var(--qd-border); }
.preset { all: unset; cursor: pointer; padding: 3px 9px; border-radius: 6px; font-size: 12px; font-weight: 500; color: var(--qd-muted); transition: background-color .12s, color .12s; }
.preset:hover { color: var(--qd-text); }
.preset[aria-pressed="true"] { background: var(--qd-panel); color: var(--qd-text); box-shadow: var(--qd-shadow); }
.preset:focus-visible { outline: 2px solid var(--qd-accent); }
.problem.warn { color: var(--qd-warn); }
.tick { display: inline-flex; align-items: center; gap: 9px; color: var(--qd-text); cursor: pointer; }
.tick input { width: 15px; height: 15px; margin: 0; accent-color: var(--qd-accent); cursor: pointer; }
.budget { padding: 16px 20px 6px; display: flex; flex-direction: column; gap: 8px; font-size: 13px; }
.budget-line { display: flex; justify-content: space-between; color: var(--qd-text-2); }
.budget-line strong { color: var(--qd-text); font-size: 15px; }
.meter { height: 8px; border-radius: 99px; background: var(--qd-hover); overflow: hidden; }
.meter span { display: block; height: 100%; min-width: 2px; border-radius: 99px; background: var(--qd-accent); transition: width .5s var(--qd-ease); }
.meter span.full { background: var(--qd-warn-mark); }
.note { display: flex; align-items: center; gap: 8px; margin: 14px 20px 0; padding: 10px 12px; border-radius: 8px; font-size: 13px; }
.note.warn { background: var(--qd-warn-soft); color: var(--qd-warn); }
.qd-card-foot { padding: 12px 20px; line-height: 1.55; }
.qd-card-foot strong { color: var(--qd-text); }

@media (max-width: 900px) {
  .settings { grid-template-columns: minmax(0, 1fr); gap: 12px; }
  .sections { position: static; flex-direction: row; overflow-x: auto; padding-bottom: 2px; scrollbar-width: none; }
  .section-link { flex: none; }
  .tiles { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .props div { grid-template-columns: minmax(0, 1fr); gap: 2px; }
  .field { grid-template-columns: minmax(0, 1fr); gap: 6px; }
  .health-detail { display: none; }
  .address { width: auto; flex: 1; min-width: 0; }
  .health { flex: none; }
}
@media (max-width: 520px) {
  .upstream { flex-wrap: wrap; }
  .address { flex-basis: calc(100% - 40px); }
  .health { margin-left: 32px; flex: 1; }
}
</style>
