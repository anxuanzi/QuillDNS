import { onUnmounted, ref, watch, type Ref } from 'vue'

/**
 * A number that glides to each new value instead of jumping, so a refreshed
 * figure reads as a change rather than a flicker. The first value is shown
 * immediately, and reduced-motion users always get the final value at once.
 */
export function useTween(source: () => number, duration = 450): Ref<number> {
  const shown = ref(source())
  const still = typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
  let frame = 0
  watch(source, (target, previous) => {
    cancelAnimationFrame(frame)
    if (still || !Number.isFinite(previous) || !Number.isFinite(target)) { shown.value = target; return }
    const from = shown.value
    const started = performance.now()
    const step = (now: number) => {
      const progress = Math.min(1, (now - started) / duration)
      const eased = 1 - Math.pow(1 - progress, 3)
      shown.value = from + (target - from) * eased
      if (progress < 1) frame = requestAnimationFrame(step)
    }
    frame = requestAnimationFrame(step)
  })
  onUnmounted(() => cancelAnimationFrame(frame))
  return shown
}
