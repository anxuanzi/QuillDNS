// Geometry shared by the SVG charts: axis ticks and curve interpolation.

/** Round axis maximum and evenly spaced ticks for a linear scale starting at 0. */
export function linearTicks(max: number, target = 4): number[] {
  if (!(max > 0)) return [0, 1]
  const rough = max / target
  const power = Math.pow(10, Math.floor(Math.log10(rough)))
  const unit = [1, 2, 2.5, 5, 10].map(step => step * power).find(step => step >= rough) ?? 10 * power
  const ticks: number[] = []
  for (let value = 0; value < max + unit * 0.999; value += unit) ticks.push(Number(value.toPrecision(12)))
  return ticks
}

/**
 * A logarithmic scale that hugs the data: the domain is rounded outward to
 * the 1-2-5 series, with ticks on decades when the data spans several and on
 * every 1-2-5 step when it does not.
 */
export function logScale(min: number, max: number): { low: number, high: number, ticks: number[] } {
  const safeMin = Math.max(min, 1e-6)
  const safeMax = Math.max(max, safeMin * 1.0001)
  const steps: number[] = []
  for (let exponent = Math.floor(Math.log10(safeMin)) - 1; exponent <= Math.ceil(Math.log10(safeMax)) + 1; exponent++) {
    for (const digit of [1, 2, 5]) steps.push(Number((digit * Math.pow(10, exponent)).toPrecision(12)))
  }
  const low = [...steps].reverse().find(step => step <= safeMin) ?? steps[0]
  const high = steps.find(step => step >= safeMax) ?? steps[steps.length - 1]
  const inside = steps.filter(step => step >= low && step <= high)
  const decades = inside.filter(step => Number.isInteger(Number(Math.log10(step).toPrecision(12))))
  if (decades.length < 3) return { low, high, ticks: inside }
  // Label the floor too when the data reaches below the lowest decade, so the
  // bottom line of the chart is never left without a value.
  return { low, high, ticks: low < decades[0] ? [low, ...decades] : decades }
}

const STEPS = [60, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400, 172800, 259200, 432000, 604800]

export interface TimeTick { time: number, label: string }

/**
 * Time-axis ticks on round local clock times. Labels are times of day inside
 * a day and dates across days, so a 7-day chart is not a row of "00:00".
 */
export function timeTicks(start: number, end: number, width: number): TimeTick[] {
  const span = (end - start) / 1000
  if (!(span > 0) || width <= 0) return []
  const wanted = Math.max(3, Math.floor(width / 88))
  const step = STEPS.find(candidate => span / candidate <= wanted) ?? STEPS[STEPS.length - 1]
  const offset = new Date(start).getTimezoneOffset() * 60
  const first = Math.ceil((start / 1000 - offset) / step) * step + offset
  const time = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hour12: false })
  const day = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric' })
  const ticks: TimeTick[] = []
  for (let at = first; at * 1000 <= end; at += step) {
    const date = new Date(at * 1000)
    const midnight = date.getHours() === 0 && date.getMinutes() === 0
    ticks.push({ time: at * 1000, label: step >= 86400 || midnight ? day.format(date) : time.format(date) })
  }
  return ticks
}

export interface Point { x: number, y: number }

/** Monotone cubic tangents: the curve never overshoots the data it connects. */
function tangents(points: Point[]): number[] {
  const n = points.length
  const slope: number[] = []
  for (let i = 0; i < n - 1; i++) slope.push((points[i + 1].y - points[i].y) / (points[i + 1].x - points[i].x || 1))
  const m: number[] = new Array(n).fill(0)
  if (n < 2) return m
  m[0] = slope[0]
  m[n - 1] = slope[n - 2]
  for (let i = 1; i < n - 1; i++) {
    if (slope[i - 1] * slope[i] <= 0) { m[i] = 0; continue }
    const harmonic = 2 / (1 / slope[i - 1] + 1 / slope[i])
    m[i] = harmonic
  }
  return m
}

const r = (value: number) => Math.round(value * 100) / 100

/** A smooth path through points, left to right, without the leading move. */
export function curve(points: Point[]): string {
  if (points.length < 2) return ''
  const m = tangents(points)
  let d = ''
  for (let i = 0; i < points.length - 1; i++) {
    const a = points[i], b = points[i + 1], dx = (b.x - a.x) / 3
    d += `C${r(a.x + dx)},${r(a.y + m[i] * dx)} ${r(b.x - dx)},${r(b.y - m[i + 1] * dx)} ${r(b.x)},${r(b.y)}`
  }
  return d
}

/** The same curve traced right to left, for the lower edge of a filled band. */
export function curveBack(points: Point[]): string {
  if (points.length < 2) return ''
  const m = tangents(points)
  let d = ''
  for (let i = points.length - 1; i > 0; i--) {
    const a = points[i], b = points[i - 1], dx = (a.x - b.x) / 3
    d += `C${r(a.x - dx)},${r(a.y - m[i] * dx)} ${r(b.x + dx)},${r(b.y + m[i - 1] * dx)} ${r(b.x)},${r(b.y)}`
  }
  return d
}

export const moveTo = (point: Point) => `M${r(point.x)},${r(point.y)}`
export const lineTo = (point: Point) => `L${r(point.x)},${r(point.y)}`
