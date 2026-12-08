// Time ranges shared by the dashboard and the query log. Presets match the
// windows the metrics API pre-aggregates; a custom absolute range is only
// meaningful for the query log.

export interface RangePreset { value: string, label: string, short: string, seconds: number }

export const RANGES: RangePreset[] = [
  { value: '1h', label: 'Last hour', short: '1h', seconds: 3600 },
  { value: '6h', label: 'Last 6 hours', short: '6h', seconds: 21600 },
  { value: '24h', label: 'Last 24 hours', short: '24h', seconds: 86400 },
  { value: '7d', label: 'Last 7 days', short: '7d', seconds: 604800 },
  { value: '30d', label: 'Last 30 days', short: '30d', seconds: 2592000 }
]

export const DEFAULT_RANGE = '24h'

export const rangeOf = (value: string): RangePreset =>
  RANGES.find(range => range.value === value) ?? RANGES.find(range => range.value === DEFAULT_RANGE)!

export const isRange = (value: string) => RANGES.some(range => range.value === value)
