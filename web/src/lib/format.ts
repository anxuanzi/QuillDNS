// Display formatting shared by every page, so the same quantity always reads
// the same way.

const integer = new Intl.NumberFormat('en-US')
const compact = new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 })

export const formatInt = (value: number | undefined | null) => integer.format(Math.round(value ?? 0))

/** 1,284 stays exact; 12.9K and 4.2M are abbreviated. */
export const formatCount = (value: number | undefined | null) => {
  const n = value ?? 0
  return Math.abs(n) < 10_000 ? integer.format(Math.round(n)) : compact.format(n)
}

/** Latency in the unit that keeps two or three significant digits. */
export function formatMs(value: number | undefined | null): string {
  const ms = value ?? 0
  if (ms === 0) return '0 ms'
  if (ms < 1) return (ms * 1000).toFixed(0) + ' µs'
  if (ms < 10) return ms.toFixed(2) + ' ms'
  if (ms < 100) return ms.toFixed(1) + ' ms'
  if (ms < 1000) return ms.toFixed(0) + ' ms'
  return (ms / 1000).toFixed(2) + ' s'
}

/** Axis-label latency: no padding zeros, so ticks read 1 ms, 10 ms, 1 s. */
export function formatMsShort(ms: number): string {
  if (ms < 1) return Number((ms * 1000).toPrecision(2)) + ' µs'
  if (ms < 1000) return Number(ms.toPrecision(3)) + ' ms'
  return Number((ms / 1000).toPrecision(3)) + ' s'
}

/**
 * Build versions are release tags ("v1.4.2"), branch builds ("main-21afb32")
 * or the development marker ("dev"). Only releases get a "v"; a bare commit
 * id, as older images were stamped with, is cut to its usual short form.
 */
export function formatVersion(version: string): string {
  if (/^v?\d+\.\d+/.test(version)) return 'v' + version.replace(/^v/, '')
  if (/^[0-9a-f]{12,40}$/.test(version)) return version.slice(0, 7)
  return version
}

export function formatPercent(ratio: number, digits = 1): string {
  if (!Number.isFinite(ratio)) return '—'
  const percent = ratio * 100
  if (percent > 0 && percent < 0.1 && digits < 2) return '<0.1%'
  return percent.toFixed(digits) + '%'
}

export function formatRate(perSecond: number): string {
  if (perSecond >= 100) return perSecond.toFixed(0) + '/s'
  if (perSecond >= 1) return perSecond.toFixed(1) + '/s'
  if (perSecond * 60 >= 1) return (perSecond * 60).toFixed(1) + '/min'
  return (perSecond * 3600).toFixed(1) + '/h'
}

export function formatBytes(bytes: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit++ }
  return (unit === 0 ? value.toFixed(0) : value.toFixed(value < 10 ? 2 : 1)) + ' ' + units[unit]
}

/** TTLs read as durations: 300 -> 5m, 3600 -> 1h, 90 -> 90s. */
export function formatTTL(seconds: number): string {
  if (seconds % 86400 === 0) return seconds / 86400 + 'd'
  if (seconds % 3600 === 0) return seconds / 3600 + 'h'
  if (seconds % 60 === 0) return seconds / 60 + 'm'
  return seconds + 's'
}

export function formatDuration(seconds: number): string {
  if (seconds < 60) return Math.floor(seconds) + 's'
  if (seconds < 3600) return Math.floor(seconds / 60) + 'm'
  if (seconds < 86400) return Math.floor(seconds / 3600) + 'h ' + Math.floor(seconds % 3600 / 60) + 'm'
  return Math.floor(seconds / 86400) + 'd ' + Math.floor(seconds % 86400 / 3600) + 'h'
}

export function formatAgo(when: string | Date | number | undefined | null, now = Date.now()): string {
  if (!when) return 'never'
  const seconds = Math.max(0, (now - new Date(when).getTime()) / 1000)
  if (seconds < 45) return 'just now'
  if (seconds < 3600) return Math.round(seconds / 60) + 'm ago'
  if (seconds < 86400) return Math.round(seconds / 3600) + 'h ago'
  return Math.round(seconds / 86400) + 'd ago'
}

const clock = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
const clockShort = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hour12: false })
const day = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric' })
const dayLong = new Intl.DateTimeFormat('en-US', { weekday: 'long', month: 'short', day: 'numeric' })
const full = new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeStyle: 'medium' })

export const formatClock = (when: string | Date | number) => clock.format(new Date(when))
export const formatClockShort = (when: string | Date | number) => clockShort.format(new Date(when))
export const formatDay = (when: string | Date | number) => day.format(new Date(when))
export const formatDateTime = (when: string | Date | number) => full.format(new Date(when))

export function formatDayHeading(when: string | Date | number): string {
  const date = new Date(when)
  const today = new Date()
  const yesterday = new Date(today.getTime() - 86400_000)
  if (date.toDateString() === today.toDateString()) return 'Today'
  if (date.toDateString() === yesterday.toDateString()) return 'Yesterday'
  return dayLong.format(date)
}

export const trimDot = (name: string) => name.length > 1 ? name.replace(/\.$/, '') : name

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}
