<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { curve, curveBack, linearTicks, lineTo, logScale, moveTo, timeTicks, type Point } from '../lib/chart'
import { formatClockShort, formatDay } from '../lib/format'

// One time-series chart for the whole console: stacked areas, lines or
// stacked columns over a shared time axis, with a legend that toggles series
// and a crosshair that reads every series at the hovered moment.

export interface ChartSeries {
  key: string
  label: string
  /** Any CSS colour; series colours live in style.css as --qd-* tokens. */
  color: string
  values: (number | null)[]
}

const props = withDefaults(defineProps<{
  /** Start of each bucket, in epoch milliseconds. */
  times: number[]
  bucketSeconds: number
  series: ChartSeries[]
  kind: 'area' | 'line' | 'bar'
  format: (value: number) => string
  /** Shorter formatter for axis labels; defaults to format. */
  axisFormat?: (value: number) => string
  height?: number
  /** Logarithmic value axis, for quantities spanning orders of magnitude. */
  log?: boolean
  /** Label of a tooltip row summing the visible series (stacked charts). */
  totalLabel?: string
  /** Optional extra tooltip line for a bucket, e.g. the raw count behind a rate. */
  note?: (index: number) => string | undefined
  emptyText?: string
  label: string
}>(), { height: 220, emptyText: 'No queries in this range' })

const root = ref<HTMLElement>()
const width = ref(640)
let observer: ResizeObserver | undefined
onMounted(() => {
  if (!root.value) return
  width.value = root.value.clientWidth || 640
  observer = new ResizeObserver(entries => { width.value = Math.max(240, entries[0].contentRect.width) })
  observer.observe(root.value)
})
onBeforeUnmount(() => observer?.disconnect())

const hidden = ref(new Set<string>())
const visible = computed(() => props.series.filter(series => !hidden.value.has(series.key)))
function toggle(key: string) {
  const next = new Set(hidden.value)
  if (next.has(key)) next.delete(key)
  else if (next.size < props.series.length - 1) next.add(key)
  hidden.value = next
}

const stacked = computed(() => props.kind !== 'line')
const margin = { left: 52, right: 12, top: 10, bottom: 24 }
const inner = computed(() => ({
  width: Math.max(10, width.value - margin.left - margin.right),
  height: props.height - margin.top - margin.bottom
}))
const count = computed(() => props.times.length)

/** Running totals per bucket, one row per visible series (stacked kinds). */
const stacks = computed(() => {
  const running = new Array<number>(count.value).fill(0)
  return visible.value.map(series => series.values.map((value, index) => {
    const base = running[index]
    running[index] = base + (value ?? 0)
    return { base, top: running[index] }
  }))
})

const extent = computed(() => {
  let max = 0
  let min = Infinity
  if (stacked.value) {
    for (const layer of stacks.value) for (const cell of layer) max = Math.max(max, cell.top)
  } else {
    for (const series of visible.value) for (const value of series.values) {
      if (value === null) continue
      max = Math.max(max, value)
      if (value > 0) min = Math.min(min, value)
    }
  }
  return { max, min: Number.isFinite(min) ? min : 0 }
})
const hasData = computed(() => extent.value.max > 0)

const scale = computed(() => {
  if (props.log && hasData.value) return logScale(extent.value.min, extent.value.max)
  const ticks = linearTicks(extent.value.max)
  return { low: 0, high: ticks[ticks.length - 1], ticks }
})
const ticks = computed(() => scale.value.ticks)
const top = computed(() => scale.value.high)
const floor = computed(() => scale.value.low)

function y(value: number): number {
  const h = inner.value.height
  if (props.log) {
    const low = Math.log10(floor.value), high = Math.log10(top.value)
    const clamped = Math.max(value, floor.value)
    return margin.top + h - (Math.log10(clamped) - low) / (high - low || 1) * h
  }
  return margin.top + h - value / (top.value || 1) * h
}
const band = computed(() => inner.value.width / Math.max(1, count.value))
function x(index: number): number {
  if (props.kind === 'bar') return margin.left + (index + 0.5) * band.value
  return margin.left + (count.value > 1 ? index / (count.value - 1) : 0.5) * inner.value.width
}

interface Shape { key: string, color: string, line: string, area?: string }

const shapes = computed<Shape[]>(() => {
  if (props.kind === 'bar' || !hasData.value) return []
  if (props.kind === 'area') {
    return visible.value.map((series, layer) => {
      const upper: Point[] = stacks.value[layer].map((cell, index) => ({ x: x(index), y: y(cell.top) }))
      const lower: Point[] = stacks.value[layer].map((cell, index) => ({ x: x(index), y: y(cell.base) }))
      const line = moveTo(upper[0]) + curve(upper)
      return { key: series.key, color: series.color, line, area: line + lineTo(lower[lower.length - 1]) + curveBack(lower) + 'Z' }
    })
  }
  // Lines break across buckets with no measurement instead of drawing through them.
  return visible.value.map(series => {
    let d = ''
    let run: Point[] = []
    const flush = () => {
      if (run.length === 1) d += moveTo(run[0]) + lineTo({ x: run[0].x + 0.01, y: run[0].y })
      else if (run.length > 1) d += moveTo(run[0]) + curve(run)
      run = []
    }
    series.values.forEach((value, index) => {
      if (value === null) flush()
      else run.push({ x: x(index), y: y(value) })
    })
    flush()
    return { key: series.key, color: series.color, line: d }
  })
})

interface Bar { key: string, color: string, x: number, y: number, width: number, height: number }
const bars = computed<Bar[]>(() => {
  if (props.kind !== 'bar' || !hasData.value) return []
  const barWidth = Math.max(1, Math.min(18, band.value - (band.value > 5 ? 2 : 0.5)))
  const out: Bar[] = []
  visible.value.forEach((series, layer) => {
    stacks.value[layer].forEach((cell, index) => {
      if (cell.top === cell.base) return
      const yTop = y(cell.top), yBase = y(cell.base)
      // A 1px surface gap separates stacked segments.
      const gap = layer > 0 && yBase - yTop > 2 ? 1 : 0
      out.push({ key: series.key + index, color: series.color, x: x(index) - barWidth / 2, y: yTop, width: barWidth, height: Math.max(1, yBase - yTop - gap) })
    })
  })
  return out
})

const xTicks = computed(() => {
  if (!count.value) return []
  const first = props.times[0]
  const last = props.times[count.value - 1]
  const spanEnd = props.kind === 'bar' ? last + props.bucketSeconds * 1000 : last
  return timeTicks(first, spanEnd, inner.value.width).map(tick => ({
    label: tick.label,
    x: margin.left + (tick.time - first) / ((spanEnd - first) || 1) * inner.value.width
  })).filter(tick => tick.x > margin.left + 14 && tick.x < width.value - margin.right - 14)
})

// ---- Hover ------------------------------------------------------------------

const hover = ref<number | null>(null)
function locate(event: PointerEvent) {
  const box = (event.currentTarget as SVGElement).getBoundingClientRect()
  const offset = event.clientX - box.left - margin.left
  const index = props.kind === 'bar'
    ? Math.floor(offset / band.value)
    : Math.round(offset / inner.value.width * (count.value - 1))
  hover.value = Math.max(0, Math.min(count.value - 1, index))
}
const hoverX = computed(() => hover.value === null ? 0 : x(hover.value))

const tip = computed(() => {
  const index = hover.value
  if (index === null || !count.value) return null
  const start = props.times[index]
  const end = Math.min(start + props.bucketSeconds * 1000, Date.now())
  const sameDay = new Date(start).toDateString() === new Date().toDateString()
  const title = (sameDay && props.bucketSeconds < 86400 ? '' : formatDay(start) + ', ') +
    formatClockShort(start) + ' – ' + formatClockShort(end)
  const rows = visible.value.map(series => ({
    key: series.key, label: series.label, color: series.color,
    value: series.values[index] === null ? '—' : props.format(series.values[index] as number)
  }))
  const total = props.totalLabel
    ? props.format(visible.value.reduce((sum, series) => sum + (series.values[index] ?? 0), 0))
    : undefined
  return { title, rows: stacked.value ? rows.reverse() : rows, total, note: props.note?.(index) }
})
const tipLeft = computed(() => hoverX.value > width.value * 0.58)

const dots = computed(() => {
  const index = hover.value
  if (index === null || props.kind === 'bar' || !hasData.value) return []
  return visible.value.map((series, layer) => {
    const value = stacked.value ? stacks.value[layer][index].top : series.values[index]
    return value === null ? null : { key: series.key, color: series.color, y: y(value) }
  }).filter((dot): dot is { key: string, color: string, y: number } => dot !== null)
})
</script>

<template>
  <figure class="chart" :aria-label="label">
    <div v-if="series.length > 1" class="legend">
      <button
        v-for="item in series" :key="item.key" type="button" class="legend-item"
        :class="{ off: hidden.has(item.key) }" :aria-pressed="!hidden.has(item.key)"
        :title="hidden.has(item.key) ? 'Show ' + item.label : 'Hide ' + item.label"
        @click="toggle(item.key)"
      >
        <span class="qd-swatch" :style="{ background: item.color }" />{{ item.label }}
      </button>
    </div>
    <div ref="root" class="plot" :style="{ height: height + 'px' }">
      <svg
        :width="width" :height="height" :viewBox="`0 0 ${width} ${height}`" role="img" :aria-label="label"
        @pointermove="locate" @pointerdown="locate" @pointerleave="hover = null"
      >
        <g class="grid">
          <template v-for="tick in ticks" :key="tick">
            <line :x1="margin.left" :x2="width - margin.right" :y1="y(tick)" :y2="y(tick)" />
            <text :x="margin.left - 8" :y="y(tick)" dy="0.32em" text-anchor="end">{{ hasData ? (axisFormat ?? format)(tick) : '' }}</text>
          </template>
          <text v-for="tick in xTicks" :key="tick.x" :x="tick.x" :y="height - 6" text-anchor="middle">{{ tick.label }}</text>
        </g>
        <g v-if="hasData" class="marks">
          <rect
            v-if="hover !== null && kind === 'bar'" class="band"
            :x="margin.left + hover * band" :y="margin.top" :width="band" :height="inner.height"
          />
          <template v-for="shape in shapes" :key="shape.key">
            <path v-if="shape.area" :d="shape.area" :fill="shape.color" class="area" />
            <path :d="shape.line" :stroke="shape.color" class="line" />
          </template>
          <rect
            v-for="bar in bars" :key="bar.key" :x="bar.x" :y="bar.y" :width="bar.width" :height="bar.height"
            :fill="bar.color" :rx="Math.min(2, bar.width / 2)"
          />
          <g v-if="hover !== null && kind !== 'bar'">
            <line class="crosshair" :x1="hoverX" :x2="hoverX" :y1="margin.top" :y2="height - margin.bottom" />
            <circle v-for="dot in dots" :key="dot.key" :cx="hoverX" :cy="dot.y" r="4" :fill="dot.color" class="dot" />
          </g>
        </g>
      </svg>
      <div v-if="!hasData" class="blank">{{ emptyText }}</div>
      <div
        v-if="tip && hasData" class="tip" :class="{ left: tipLeft }"
        :style="tipLeft ? { right: width - hoverX + 14 + 'px' } : { left: hoverX + 14 + 'px' }"
      >
        <div class="tip-title">{{ tip.title }}</div>
        <div v-for="row in tip.rows" :key="row.key" class="tip-row">
          <span class="qd-swatch" :style="{ background: row.color }" />
          <span class="tip-label">{{ row.label }}</span>
          <span class="tip-value num">{{ row.value }}</span>
        </div>
        <div v-if="tip.total" class="tip-row total">
          <span class="tip-label">{{ totalLabel }}</span>
          <span class="tip-value num">{{ tip.total }}</span>
        </div>
        <div v-if="tip.note" class="tip-note">{{ tip.note }}</div>
      </div>
    </div>
  </figure>
</template>

<style scoped>
.chart { margin: 0; min-width: 0; }
.legend { display: flex; flex-wrap: wrap; gap: 2px 4px; margin: -2px 0 6px -6px; }
.legend-item {
  all: unset;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 6px;
  border-radius: 6px;
  font-size: 12px;
  color: var(--qd-text-2);
  cursor: pointer;
  transition: background-color .12s, opacity .12s;
}
.legend-item:hover { background: var(--qd-hover); }
.legend-item:focus-visible { outline: 2px solid var(--qd-accent); }
.legend-item.off { opacity: .45; text-decoration: line-through; }
.plot { position: relative; width: 100%; }
svg { display: block; touch-action: pan-y; overflow: visible; }
.grid line { stroke: var(--qd-grid); stroke-width: 1; shape-rendering: crispEdges; }
.grid text { fill: var(--qd-dim); font-size: 11px; font-variant-numeric: tabular-nums; }
.marks { animation: qd-fade .45s ease both; }
.area { fill-opacity: var(--qd-area-opacity); stroke: none; }
.line { fill: none; stroke-width: 2; stroke-linejoin: round; stroke-linecap: round; }
.band { fill: var(--qd-hover); }
.crosshair { stroke: var(--qd-border-strong); stroke-width: 1; shape-rendering: crispEdges; }
.dot { stroke: var(--qd-panel); stroke-width: 2; }
.blank {
  position: absolute;
  inset: 0 0 24px 52px;
  display: grid;
  place-items: center;
  color: var(--qd-dim);
  font-size: 13px;
}
.tip {
  position: absolute;
  top: 6px;
  z-index: 5;
  min-width: 168px;
  padding: 9px 11px;
  border-radius: 10px;
  background: var(--qd-panel);
  border: 1px solid var(--qd-border-strong);
  box-shadow: var(--qd-shadow-pop);
  pointer-events: none;
  font-size: 12px;
  animation: qd-fade .12s ease both;
}
.tip-title { font-weight: 600; color: var(--qd-text); margin-bottom: 6px; white-space: nowrap; }
.tip-row { display: flex; align-items: center; gap: 7px; padding: 1.5px 0; white-space: nowrap; }
.tip-label { color: var(--qd-muted); flex: 1; }
.tip-value { color: var(--qd-text); font-weight: 600; margin-left: 14px; }
.tip-row.total { margin-top: 5px; padding-top: 6px; border-top: 1px solid var(--qd-border); }
.tip-note { margin-top: 5px; color: var(--qd-dim); white-space: nowrap; }
</style>
