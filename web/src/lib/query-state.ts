import { ref, watch, type Ref } from 'vue'
import { useRoute, useRouter, type Router } from 'vue-router'

// Page state that belongs in the address bar. Each param is a ref that reads
// from the query string and writes back to it, so reloading, bookmarking or
// sharing the URL restores exactly what is on screen.

let pending: Record<string, string | undefined> | null = null

/**
 * Merge a patch into the current query string. Writes made in the same tick
 * are folded into one navigation; without that, two params changed together
 * would each start from the old URL and the second would undo the first.
 */
export function patchQuery(router: Router, patch: Record<string, string | undefined>) {
  if (!pending) {
    pending = {}
    queueMicrotask(() => {
      const changes = pending!
      pending = null
      const route = router.currentRoute.value
      const query = { ...route.query }
      for (const [key, value] of Object.entries(changes)) {
        if (value === undefined || value === '') delete query[key]
        else query[key] = value
      }
      void router.replace({ path: route.path, query, hash: route.hash })
    })
  }
  Object.assign(pending, patch)
}

const first = (value: unknown): string | undefined =>
  Array.isArray(value) ? (value[0] ?? undefined) : typeof value === 'string' ? value : undefined

/**
 * A string query parameter. The fallback is the value the param has when it
 * is absent from the URL, and writing the fallback removes it again, so
 * default views keep a clean address.
 */
export function useQueryParam(name: string, fallback = ''): Ref<string> {
  const route = useRoute()
  const router = useRouter()
  const path = route.path
  const state = ref(first(route.query[name]) ?? fallback)
  watch(() => route.query[name], value => {
    // The page's own params must not react while another page is routing in.
    if (route.path !== path) return
    const next = first(value) ?? fallback
    if (next !== state.value) state.value = next
  })
  watch(state, value => {
    if (route.path !== path) return
    if ((first(route.query[name]) ?? fallback) !== value) {
      patchQuery(router, { [name]: value === fallback ? undefined : value })
    }
  })
  return state
}

/** A comma-separated list parameter, e.g. ?type=A,CNAME. */
export function useQueryList(name: string): Ref<string[]> {
  const raw = useQueryParam(name)
  const list = ref<string[]>(raw.value ? raw.value.split(',') : [])
  watch(raw, value => {
    if (value !== list.value.join(',')) list.value = value ? value.split(',') : []
  })
  watch(list, value => { raw.value = value.join(',') }, { deep: true })
  return list
}

/** Debounce free-text input before it reaches the URL and the server. */
export function useDebouncedParam(param: Ref<string>, delay = 250): Ref<string> {
  const input = ref(param.value)
  let timer: ReturnType<typeof setTimeout> | undefined
  watch(input, value => {
    clearTimeout(timer)
    timer = setTimeout(() => { param.value = value.trim() }, delay)
  })
  watch(param, value => { if (value !== input.value.trim()) input.value = value })
  return input
}
