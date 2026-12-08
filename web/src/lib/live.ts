import { onMounted, onUnmounted, ref, watch } from 'vue'

// One auto-refresh setting for the whole console, like a dashboard's refresh
// picker: every page that shows live data follows it.

const storageKey = 'quilldns:refresh-seconds'
export const REFRESH_CHOICES = [
  { label: 'Off', value: 0 },
  { label: '5s', value: 5 },
  { label: '15s', value: 15 },
  { label: '1m', value: 60 }
]

function saved(): number {
  try {
    const value = Number(window.localStorage.getItem(storageKey))
    if (REFRESH_CHOICES.some(choice => choice.value === value) && window.localStorage.getItem(storageKey) !== null) return value
  } catch {
    // Storage may be unavailable; the default still applies for this session.
  }
  return 5
}

export const refreshSeconds = ref(saved())
/** Incremented by the manual refresh button; pages refetch when it changes. */
export const refreshNonce = ref(0)
/** When the visible page last received fresh data. */
export const lastRefreshed = ref<Date | null>(null)
/** True while the visible page is fetching. */
export const refreshing = ref(false)

watch(refreshSeconds, value => {
  try { window.localStorage.setItem(storageKey, String(value)) } catch { /* session-only */ }
})

export function refreshNow() { refreshNonce.value++ }

/**
 * Run fn on the shared refresh cadence while the component is mounted. A
 * hidden tab never polls, and catches up the moment it becomes visible.
 */
export function useAutoRefresh(fn: () => unknown) {
  let timer: ReturnType<typeof setInterval> | undefined
  let active = 0
  const run = async () => {
    active++
    refreshing.value = true
    try {
      await fn()
      lastRefreshed.value = new Date()
    } finally {
      if (--active === 0) refreshing.value = false
    }
  }
  const schedule = () => {
    clearInterval(timer)
    timer = undefined
    if (refreshSeconds.value > 0) {
      timer = setInterval(() => { if (!document.hidden) void run() }, refreshSeconds.value * 1000)
    }
  }
  const onVisible = () => { if (!document.hidden && refreshSeconds.value > 0) void run() }
  const stop = [watch(refreshSeconds, schedule), watch(refreshNonce, () => { void run() })]
  onMounted(() => {
    lastRefreshed.value = new Date()
    schedule()
    document.addEventListener('visibilitychange', onVisible)
  })
  onUnmounted(() => {
    clearInterval(timer)
    document.removeEventListener('visibilitychange', onVisible)
    stop.forEach(off => off())
    refreshing.value = false
  })
}
