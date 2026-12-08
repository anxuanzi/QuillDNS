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
  if (!dirty.value || to.name === 'settings') return true
  return confirm({ title: 'Discard unsaved upstream changes?', description: 'The resolver list was edited but not saved.', confirmLabel: 'Discard changes', danger: true })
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
              <div class="tile"><span class="qd-label">Evictions</span><strong class="num">{{ formatCount(stats?.evictions) }}</strong><span class="dim">dropped to make room</span></div>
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
                  <template v-else><span class="qd-chip warn"><span class="dot" />No sign-in</span><span class="muted">Only reachable on this machine unless you put a proxy in front.</span></template>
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
              <div><dt>Row budget</dt><dd class="num">{{ formatInt(log?.max_rows) }} rows <code class="mono dim">QUILLDNS_LOG_MAX_ROWS</code></dd></div>
              <div><dt>Retention</dt><dd class="num">{{ log?.retention_days }} days <code class="mono dim">QUILLDNS_LOG_RETENTION_DAYS</code></dd></div>
              <div><dt>Size on disk</dt><dd class="num">{{ formatBytes(log?.size_bytes ?? 0) }}</dd></div>
              <div><dt>Data directory</dt><dd class="mono">{{ system?.runtime.data_path }}</dd></div>
            </dl>
            <footer v-if="coverage" class="qd-card-foot">
              <template v-if="coverage.byRows">
                The row budget is full, so the log reaches back only <strong>{{ formatDuration(coverage.seconds) }}</strong> at the current rate of about {{ formatCount(coverage.perDay) }} queries a day.
                To keep {{ log?.retention_days }} days of searchable history, set <code class="mono">QUILLDNS_LOG_MAX_ROWS</code> to about {{ formatCount(Math.min(5_000_000, coverage.perDay * (log?.retention_days ?? 7))) }}<template v-if="coverage.perDay * (log?.retention_days ?? 7) > 5_000_000"> (the maximum)</template>.
              </template>
              <template v-else>The log currently reaches back {{ formatDuration(coverage.seconds) }}. Older rows are removed after {{ log?.retention_days }} days or when the row budget is reached, whichever comes first.</template>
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
