<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { defineShortcuts, useToast } from '@nuxt/ui/composables'
import { api, errorMessage } from './lib/api'
import { useColorMode } from './lib/theme'
import { useRecords, useResolver, useSession, useSystem } from './lib/shared'
import { formatCount, formatDuration, formatVersion, trimDot } from './lib/format'
import { bottomBarOpen } from './lib/confirm'
import ConfirmHost from './components/ConfirmHost.vue'
import RefreshControl from './components/RefreshControl.vue'

const route = useRoute()
const router = useRouter()
const toast = useToast()
const { mode, toggle: toggleTheme } = useColorMode()

const { data: session } = useSession()
const { data: system, refetch: refetchSystem } = useSystem()
const { data: resolver, refetch: refetchResolver, error: resolverError } = useResolver()
const { data: records } = useRecords()

// The sidebar's health line is the one thing that should stay current on
// every page, so the shell polls it slowly on its own.
let poll: ReturnType<typeof setInterval>
onMounted(() => {
  poll = setInterval(() => {
    if (document.hidden) return
    void refetchResolver()
    void refetchSystem()
  }, 15_000)
})
onUnmounted(() => clearInterval(poll))

const upstreams = computed(() => resolver.value?.upstreams ?? [])
const unhealthy = computed(() => upstreams.value.filter(upstream => upstream.status !== 'healthy'))
const health = computed(() => {
  if (resolverError.value) return { tone: 'bad', label: 'Server unreachable' }
  if (!resolver.value) return { tone: 'idle', label: 'Connecting…' }
  if (!upstreams.value.length) return { tone: 'warn', label: 'No upstream resolvers' }
  if (unhealthy.value.length === upstreams.value.length) return { tone: 'bad', label: 'All upstreams failing' }
  if (unhealthy.value.length) return { tone: 'warn', label: unhealthy.value.length + ' of ' + upstreams.value.length + ' upstreams degraded' }
  return { tone: 'good', label: 'Resolver healthy' }
})

const nav = computed(() => [
  { to: '/', label: 'Overview', icon: 'i-lucide-layout-dashboard', exact: true },
  { to: '/records', label: 'DNS Records', icon: 'i-lucide-list-tree', count: records.value?.data.length },
  { to: '/queries', label: 'Query Logs', icon: 'i-lucide-scroll-text' },
  { to: '/lookup', label: 'Lookup', icon: 'i-lucide-search-check' },
  { to: '/settings', label: 'Settings', icon: 'i-lucide-settings-2' }
])
const isActive = (item: { to: string, exact?: boolean }) => item.exact ? route.path === item.to : route.path.startsWith(item.to)

// A range chosen on one time-based page follows the reader to the next.
function target(to: string) {
  const carried = route.meta.ranged && typeof route.query.range === 'string' && (to === '/' || to === '/queries')
  return carried ? { path: to, query: { range: route.query.range } } : { path: to }
}

const collapsedKey = 'quilldns:sidebar-collapsed'
const collapsed = ref(false)
try { collapsed.value = window.localStorage.getItem(collapsedKey) === '1' } catch { /* default expanded */ }
watch(collapsed, value => { try { window.localStorage.setItem(collapsedKey, value ? '1' : '0') } catch { /* session only */ } })
const drawer = ref(false)
watch(() => route.fullPath, () => { drawer.value = false })

// ---- Command palette --------------------------------------------------------

const palette = ref(false)
const term = ref('')
watch(palette, open => { if (!open) term.value = '' })
function run(action: () => unknown) {
  palette.value = false
  void action()
}
const groups = computed(() => {
  const query = term.value.trim()
  const dynamic = query ? [{
    id: 'search',
    label: 'Search',
    ignoreFilter: true,
    items: [
      { label: 'Look up ' + query, icon: 'i-lucide-search-check', onSelect: () => run(() => router.push({ path: '/lookup', query: { name: query } })) },
      { label: 'Search query logs for ' + query, icon: 'i-lucide-scroll-text', onSelect: () => run(() => router.push({ path: '/queries', query: { q: query } })) },
      { label: 'Find records matching ' + query, icon: 'i-lucide-list-tree', onSelect: () => run(() => router.push({ path: '/records', query: { q: query } })) }
    ]
  }] : []
  return [
    {
      id: 'pages',
      label: 'Go to',
      items: nav.value.map(item => ({ label: item.label, icon: item.icon, onSelect: () => run(() => router.push(item.to)) }))
    },
    {
      id: 'actions',
      label: 'Actions',
      items: [
        { label: 'Add DNS record', icon: 'i-lucide-plus', onSelect: () => run(() => router.push({ path: '/records', query: { new: '1' } })) },
        { label: 'Import records', icon: 'i-lucide-upload', onSelect: () => run(() => router.push({ path: '/records', query: { import: '1' } })) },
        { label: 'Show failing queries', icon: 'i-lucide-triangle-alert', onSelect: () => run(() => router.push({ path: '/queries', query: { rcode: '!NOERROR' } })) },
        { label: 'Edit upstream resolvers', icon: 'i-lucide-server', onSelect: () => run(() => router.push('/settings/upstreams')) },
        { label: 'Clear query log or change retention', icon: 'i-lucide-hard-drive', onSelect: () => run(() => router.push('/settings/storage')) },
        { label: mode.value === 'light' ? 'Switch to dark theme' : 'Switch to light theme', icon: mode.value === 'light' ? 'i-lucide-moon' : 'i-lucide-sun', onSelect: () => run(toggleTheme) }
      ]
    },
    ...dynamic,
    {
      id: 'records',
      label: 'Records',
      items: (records.value?.data ?? []).map(record => ({
        label: trimDot(record.name),
        suffix: record.type + '  ' + record.value,
        icon: 'i-lucide-file-text',
        onSelect: () => run(() => router.push({ path: '/records', query: { edit: record.id } }))
      }))
    }
  ]
})
defineShortcuts({
  meta_k: { usingInput: true, handler: () => { palette.value = !palette.value } },
  '/': () => { palette.value = true }
})

async function signOut() {
  try {
    await api.logout()
    window.location.assign('/')
  } catch (error) {
    toast.add({ title: 'Could not sign out', description: errorMessage(error), color: 'error', icon: 'i-lucide-circle-x' })
  }
}
const userItems = computed(() => [[
  { label: session.value?.email ?? session.value?.subject ?? (session.value?.mode === 'password' ? 'Signed in with password' : 'Signed in'), type: 'label' as const },
  { label: 'Access settings', icon: 'i-lucide-shield', onSelect: () => router.push('/settings/access') },
  { label: 'Sign out', icon: 'i-lucide-log-out', onSelect: signOut }
]])
const canSignOut = computed(() => session.value?.authenticated && session.value.mode !== 'local')
</script>

<template>
  <UApp :toaster="{ position: 'bottom-right', ui: { viewport: bottomBarOpen ? 'qd-toasts qd-toasts-raised' : 'qd-toasts' } }" :tooltip="{ delayDuration: 250 }">
    <div class="shell" :class="{ collapsed, drawer }">
      <Transition name="fade"><div v-if="drawer" class="scrim" @click="drawer = false" /></Transition>
      <aside class="sidebar" aria-label="Primary">
        <RouterLink to="/" class="brand" aria-label="QuillDNS overview">
          <img src="/brand/quilldns-mark.svg" alt="" width="28" height="28">
          <span class="brand-name">QuillDNS</span>
        </RouterLink>
        <nav>
          <RouterLink
            v-for="item in nav" :key="item.to" :to="target(item.to)" class="nav-item"
            :class="{ active: isActive(item) }" :aria-current="isActive(item) ? 'page' : undefined" :title="collapsed ? item.label : undefined"
          >
            <UIcon :name="item.icon" class="nav-icon" />
            <span class="nav-label">{{ item.label }}</span>
            <span v-if="item.count" class="nav-count num">{{ formatCount(item.count) }}</span>
          </RouterLink>
        </nav>
        <div class="sidebar-foot">
          <RouterLink to="/settings/upstreams" class="health" :class="health.tone" :title="health.label + (system ? ' · ' + formatVersion(system.version) : '')">
            <span class="health-dot" />
            <span class="health-text">
              <strong>{{ health.label }}</strong>
              <span v-if="system">{{ formatVersion(system.version) }} · up {{ formatDuration(system.uptime_seconds) }}</span>
            </span>
          </RouterLink>
          <button type="button" class="collapse" :aria-label="collapsed ? 'Expand sidebar' : 'Collapse sidebar'" @click="collapsed = !collapsed">
            <UIcon :name="collapsed ? 'i-lucide-panel-left-open' : 'i-lucide-panel-left-close'" />
            <span class="nav-label">Collapse</span>
          </button>
        </div>
      </aside>

      <div class="main">
        <header class="topbar">
          <UButton class="menu" icon="i-lucide-menu" color="neutral" variant="ghost" aria-label="Open navigation" @click="drawer = true" />
          <h1>{{ route.meta.title }}</h1>
          <div id="qd-topbar-slot" class="topbar-slot" />
          <button type="button" class="search" aria-label="Search and commands" @click="palette = true">
            <UIcon name="i-lucide-search" />
            <span class="search-text">Search or jump to…</span>
            <span class="search-kbd"><UKbd value="meta" size="sm" /><UKbd value="K" size="sm" /></span>
          </button>
          <RefreshControl />
          <UTooltip :text="mode === 'light' ? 'Switch to dark theme' : 'Switch to light theme'">
            <UButton
              :icon="mode === 'light' ? 'i-lucide-moon' : 'i-lucide-sun'" color="neutral" variant="ghost"
              :aria-label="mode === 'light' ? 'Switch to dark theme' : 'Switch to light theme'" @click="toggleTheme"
            />
          </UTooltip>
          <UDropdownMenu v-if="canSignOut" :items="userItems" :content="{ align: 'end' }">
            <UButton icon="i-lucide-circle-user-round" color="neutral" variant="ghost" aria-label="Account" />
          </UDropdownMenu>
        </header>
        <main>
          <RouterView v-slot="{ Component }">
            <Transition name="page" mode="out-in">
              <component :is="Component" :key="route.name" />
            </Transition>
          </RouterView>
        </main>
      </div>
    </div>

    <UModal v-model:open="palette" title="Search and commands" description="Jump to a page, run an action or find a record." :ui="{ content: 'max-w-xl p-0 overflow-hidden' }">
      <template #content>
        <UCommandPalette
          v-model:search-term="term" :groups="groups" placeholder="Search records, pages and actions…"
          close class="h-96" :fuse="{ resultLimit: 24, fuseOptions: { keys: ['label', 'suffix'], threshold: 0.3, ignoreLocation: true } }"
          @update:open="palette = $event"
        />
      </template>
    </UModal>
    <ConfirmHost />
  </UApp>
</template>

<style scoped>
.shell {
  display: flex;
  min-height: 100vh;
  /* Keeps the shell's sticky layers in their own stacking context, so dialogs
     and slideovers portalled to <body> always sit above the top bar. */
  isolation: isolate;
}
.sidebar {
  position: sticky;
  top: 0;
  z-index: 30;
  flex: none;
  width: var(--qd-sidebar-width);
  height: 100vh;
  display: flex;
  flex-direction: column;
  padding: 12px 10px;
  background: var(--qd-panel);
  border-right: 1px solid var(--qd-border);
  transition: width .22s var(--qd-ease), transform .24s var(--qd-ease);
}
.brand { display: flex; align-items: center; gap: 10px; height: 36px; padding: 0 6px; margin-bottom: 14px; text-decoration: none; color: var(--qd-text); border-radius: 8px; }
.brand img { flex: none; border-radius: 7px; }
.brand-name { font-size: 16px; font-weight: 700; letter-spacing: -.02em; white-space: nowrap; }
nav { display: flex; flex-direction: column; gap: 2px; }
.nav-item, .collapse {
  all: unset;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 10px;
  height: 36px;
  padding: 0 10px;
  border-radius: 8px;
  color: var(--qd-muted);
  font-size: 13.5px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  overflow: hidden;
  transition: background-color .14s, color .14s;
}
.nav-item:hover, .collapse:hover { background: var(--qd-hover); color: var(--qd-text); }
.nav-item:focus-visible, .collapse:focus-visible { outline: 2px solid var(--qd-accent); outline-offset: -2px; }
.nav-item.active { background: var(--qd-accent-soft); color: var(--qd-accent); font-weight: 600; }
.nav-icon, .collapse :deep(.iconify) { width: 17px; height: 17px; flex: none; }
.nav-label { flex: 1; }
.nav-count { font-size: 11px; font-weight: 600; padding: 1px 7px; border-radius: 99px; background: var(--qd-hover); color: var(--qd-muted); }
.nav-item.active .nav-count { background: transparent; color: inherit; }
.sidebar-foot { margin-top: auto; display: flex; flex-direction: column; gap: 6px; }
.health {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 10px;
  border-radius: 10px;
  border: 1px solid var(--qd-border);
  background: var(--qd-sunken);
  text-decoration: none;
  overflow: hidden;
  transition: border-color .14s;
}
.health:hover { border-color: var(--qd-border-strong); }
.health-dot { width: 9px; height: 9px; border-radius: 99px; flex: none; background: var(--qd-dim); color: var(--qd-dim); margin-left: 4px; }
.health.good .health-dot { background: var(--qd-good); color: var(--qd-good); animation: qd-pulse 2.4s infinite; }
.health.warn .health-dot { background: var(--qd-warn-mark); color: var(--qd-warn-mark); }
.health.bad .health-dot { background: var(--qd-bad-mark); color: var(--qd-bad-mark); animation: qd-pulse 1.2s infinite; }
.health-text { display: flex; flex-direction: column; min-width: 0; font-size: 11.5px; color: var(--qd-muted); white-space: nowrap; }
.health-text strong { font-size: 12.5px; font-weight: 600; color: var(--qd-text); overflow: hidden; text-overflow: ellipsis; }
.health-text span { overflow: hidden; text-overflow: ellipsis; }

.collapsed .sidebar { width: 58px; }
.collapsed .nav-label, .collapsed .nav-count, .collapsed .brand-name, .collapsed .health-text { display: none; }
.collapsed .health { justify-content: center; padding: 11px 0; }
.collapsed .health-dot { margin: 0; }
.collapsed .nav-item, .collapsed .collapse { justify-content: center; padding: 0; }
.collapsed .brand { justify-content: center; padding: 0; }

.main { flex: 1; min-width: 0; display: flex; flex-direction: column; }
.topbar {
  position: sticky;
  top: 0;
  z-index: 20;
  display: flex;
  align-items: center;
  gap: 10px;
  height: var(--qd-topbar-height);
  padding: 0 24px;
  background: color-mix(in srgb, var(--qd-canvas) 86%, transparent);
  backdrop-filter: saturate(1.4) blur(10px);
  border-bottom: 1px solid var(--qd-border);
}
h1 { margin: 0; min-width: 0; font-size: 17px; font-weight: 650; letter-spacing: -.015em; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.topbar-slot { margin-left: auto; display: flex; align-items: center; gap: 8px; flex: none; }
.menu { display: none; }
.search {
  all: unset;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 32px;
  width: 232px;
  padding: 0 6px 0 10px;
  border: 1px solid var(--qd-border);
  border-radius: 8px;
  background: var(--qd-panel);
  color: var(--qd-dim);
  font-size: 13px;
  cursor: pointer;
  transition: border-color .14s, color .14s;
}
.search:hover { border-color: var(--qd-border-strong); color: var(--qd-muted); }
.search:focus-visible { outline: 2px solid var(--qd-accent); }
.search-text { flex: 1; white-space: nowrap; overflow: hidden; }
.search-kbd { display: flex; gap: 2px; }
main { flex: 1; min-width: 0; }
.scrim { position: fixed; inset: 0; z-index: 29; background: rgba(8, 15, 28, .45); }

@media (max-width: 1280px) {
  .search { width: 34px; padding: 0; justify-content: center; }
  .search-text, .search-kbd { display: none; }
}
@media (max-width: 900px) {
  .sidebar { position: fixed; left: 0; transform: translateX(-102%); width: 248px !important; box-shadow: var(--qd-shadow-pop); }
  .drawer .sidebar { transform: none; }
  .collapse { display: none; }
  .collapsed .nav-label, .collapsed .brand-name, .collapsed .health-text { display: revert; }
  .collapsed .nav-count { display: inline; }
  .collapsed .nav-item { justify-content: flex-start; padding: 0 10px; }
  .collapsed .brand { justify-content: flex-start; padding: 0 6px; }
  .collapsed .health { justify-content: flex-start; padding: 9px 10px; }
  .menu { display: inline-flex; margin-left: -8px; }
  .topbar { padding: 0 12px; gap: 6px; }
  h1 { font-size: 15px; overflow: hidden; text-overflow: ellipsis; }
}
@media (max-width: 520px) {
  .search { display: none; }
}
</style>
