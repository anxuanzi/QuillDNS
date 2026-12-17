<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, errorMessage, type LookupResult } from '../../lib/api'
import { formatAgo, formatMs, formatTTL, trimDot } from '../../lib/format'
import { patchQuery, useQueryParam } from '../../lib/query-state'
import { useRouter } from 'vue-router'
import CopyButton from '../../components/CopyButton.vue'
import RcodeBadge from '../../components/RcodeBadge.vue'
import SourceBadge from '../../components/SourceBadge.vue'
import TypeBadge from '../../components/TypeBadge.vue'

// Ask this resolver a question and see exactly how it answers: from a local
// record, from cache, or by forwarding. The question lives in the URL, so a
// lookup can be shared ("look, this is what the office DNS says").
const router = useRouter()
const nameParam = useQueryParam('name')
const typeParam = useQueryParam('type', 'A')

const TYPES = ['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'SRV', 'PTR', 'CAA', 'NS', 'SOA', 'HTTPS']
const name = ref(nameParam.value)
const type = ref(TYPES.includes(typeParam.value.toUpperCase()) ? typeParam.value.toUpperCase() : 'A')

const result = ref<LookupResult>()
const error = ref('')
const loading = ref(false)

interface Past { name: string, type: string, rcode: string, source: string, at: string }
const historyKey = 'quilldns:lookups'
const history = ref<Past[]>([])
try { history.value = JSON.parse(window.localStorage.getItem(historyKey) ?? '[]') } catch { /* no history */ }
function remember(entry: Past) {
  history.value = [entry, ...history.value.filter(past => past.name !== entry.name || past.type !== entry.type)].slice(0, 12)
  try { window.localStorage.setItem(historyKey, JSON.stringify(history.value)) } catch { /* session only */ }
}
function clearHistory() {
  history.value = []
  try { window.localStorage.removeItem(historyKey) } catch { /* nothing stored */ }
}

let sequence = 0
async function run() {
  const question = name.value.trim().replace(/^https?:\/\//, '').replace(/[/?#].*$/, '')
  if (!question) return
  name.value = question
  patchQuery(router, { name: question, type: type.value === 'A' ? undefined : type.value })
  const ticket = ++sequence
  loading.value = true
  error.value = ''
  try {
    const answer = await api.lookup(question, type.value)
    if (ticket !== sequence) return
    result.value = answer
    remember({ name: trimDot(answer.name), type: answer.type, rcode: answer.rcode, source: answer.source, at: new Date().toISOString() })
  } catch (cause) {
    if (ticket !== sequence) return
    result.value = undefined
    error.value = errorMessage(cause)
  } finally {
    if (ticket === sequence) loading.value = false
  }
}
function again(past: Past) {
  name.value = past.name
  type.value = past.type
  void run()
}
onMounted(() => { if (name.value) void run() })
// Following a link to another lookup while already on this page.
watch([nameParam, typeParam], ([nextName, nextType]) => {
  if (nextName && (nextName !== name.value.trim() || nextType.toUpperCase() !== type.value)) {
    name.value = nextName
    type.value = TYPES.includes(nextType.toUpperCase()) ? nextType.toUpperCase() : 'A'
    void run()
  }
})

const answers = computed(() => (result.value?.answers ?? []).map((line, index) => {
  const [owner, ttl, , rrtype, ...data] = line.split(/\t+/)
  return { key: index, owner: trimDot(owner ?? ''), ttl: Number(ttl) || 0, type: rrtype ?? '', data: data.join(' ') }
}))

const verdict = computed(() => {
  const answer = result.value
  if (!answer) return null
  if (answer.rcode === 'NXDOMAIN') return { tone: 'warn', icon: 'i-lucide-circle-help', title: 'This name does not exist', text: 'No local record matches and the upstream resolvers say there is no such domain.' }
  if (answer.rcode !== 'NOERROR') return { tone: 'bad', icon: 'i-lucide-triangle-alert', title: 'The lookup failed (' + answer.rcode + ')', text: 'The upstream resolvers refused, failed or timed out. Check their health in Settings.' }
  if (!answer.answers.length && answer.source === 'local') return { tone: 'warn', icon: 'i-lucide-circle-dashed', title: 'This name is local, but has no ' + answer.type + ' record', text: 'QuillDNS holds this name, so it answered with an empty result (NODATA) and did not ask upstream. Add a ' + answer.type + ' record here if clients need one.' }
  if (!answer.answers.length) return { tone: 'warn', icon: 'i-lucide-circle-dashed', title: 'The name exists, but has no ' + answer.type + ' records', text: 'This is an empty answer (NODATA). Clients asking for ' + answer.type + ' get nothing; other record types may still resolve.' }
  if (answer.source === 'local') return { tone: 'good', icon: 'i-lucide-circle-check', title: 'Answered by a local record', text: 'QuillDNS answered this itself; nothing was sent upstream.' }
  if (answer.source === 'cache') return { tone: 'good', icon: 'i-lucide-circle-check', title: 'Answered from the resolver cache', text: 'A recent upstream answer was reused. Flush the cache in Settings to force a fresh lookup.' }
  return { tone: 'good', icon: 'i-lucide-circle-check', title: 'Answered by an upstream resolver', text: 'No local record matches this name, so the question was forwarded.' }
})
</script>

<template>
  <div class="qd-page">
    <div class="qd-grid">
      <div class="col-8 main">
        <section class="qd-card qd-rise">
          <form class="ask" @submit.prevent="run">
            <UInput
              v-model="name" size="xl" icon="i-lucide-search-check" placeholder="app.internal.example.com" class="ask-name mono"
              aria-label="Name to look up" autofocus autocomplete="off" spellcheck="false" autocapitalize="off"
            />
            <USelect v-model="type" :items="TYPES" size="xl" class="ask-type" aria-label="Record type" />
            <UButton type="submit" size="xl" :loading="loading" :disabled="!name.trim()">Resolve</UButton>
          </form>
          <p class="ask-help">Asks this QuillDNS instance exactly as a client would. Local records win, then the cache, then the upstream resolvers.</p>
        </section>

        <Transition name="page" mode="out-in">
          <section v-if="error" key="error" class="qd-card">
            <div class="qd-empty">
              <UIcon name="i-lucide-circle-x" class="icon" /><strong>The lookup could not run</strong><span>{{ error }}</span>
            </div>
          </section>
          <section v-else-if="result && verdict" :key="result.name + result.type + result.duration_ms" class="qd-card">
            <div class="verdict" :class="verdict.tone">
              <UIcon :name="verdict.icon" class="verdict-icon" />
              <div class="verdict-text"><strong>{{ verdict.title }}</strong><span>{{ verdict.text }}</span></div>
            </div>
            <dl class="facts">
              <div><dt>Question</dt><dd class="mono">{{ trimDot(result.name) }} <TypeBadge :type="result.type" /></dd></div>
              <div><dt>Response</dt><dd><RcodeBadge :rcode="result.rcode" /></dd></div>
              <div><dt>Answered by</dt><dd><SourceBadge :source="result.source" /></dd></div>
              <div><dt>Took</dt><dd class="num">{{ formatMs(result.duration_ms) }}</dd></div>
            </dl>
            <div v-if="answers.length" class="qd-table-wrap answers">
              <table class="qd-table">
                <thead><tr><th>Name</th><th>Type</th><th>Answer</th><th class="right">TTL</th></tr></thead>
                <tbody>
                  <tr v-for="answer in answers" :key="answer.key">
                    <td class="mono">{{ answer.owner }}</td>
                    <td><TypeBadge :type="answer.type" /></td>
                    <td class="mono data"><span>{{ answer.data }}</span><CopyButton :text="answer.data" /></td>
                    <td class="right num">{{ formatTTL(answer.ttl) }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
            <footer class="qd-card-foot next">
              <UButton v-if="result.source === 'local'" :to="{ path: '/records', query: { q: trimDot(result.name) } }" color="neutral" variant="outline" size="sm" icon="i-lucide-list-tree">Show the local record</UButton>
              <UButton v-else :to="{ path: '/records', query: { new: '1', name: trimDot(result.name) } }" color="neutral" variant="outline" size="sm" icon="i-lucide-plus">Answer this name locally</UButton>
              <UButton :to="{ path: '/queries', query: { name: result.name } }" color="neutral" variant="ghost" size="sm" icon="i-lucide-scroll-text">Queries for this name</UButton>
              <UButton v-if="result.source === 'cache'" to="/settings/cache" color="neutral" variant="ghost" size="sm" icon="i-lucide-eraser">Cache settings</UButton>
            </footer>
          </section>
          <section v-else-if="!loading" key="idle" class="qd-card">
            <div class="qd-empty" style="padding: 44px 16px">
              <UIcon name="i-lucide-search-check" class="icon" /><strong>Check how a name resolves</strong>
              <span>Useful after adding a record, or when a client reports that something "does not resolve".</span>
            </div>
          </section>
        </Transition>
      </div>

      <aside class="qd-card col-4 qd-rise" style="--i: 1">
        <header class="qd-card-head">
          <h2 class="qd-card-title">Recent lookups</h2>
          <div class="qd-card-tools">
            <UButton v-if="history.length" color="neutral" variant="link" size="xs" @click="clearHistory">Clear</UButton>
          </div>
        </header>
        <div class="qd-card-body">
          <TransitionGroup v-if="history.length" name="list" tag="ul" class="history">
            <li v-for="past in history" :key="past.name + past.type">
              <button type="button" @click="again(past)">
                <TypeBadge :type="past.type" />
                <span class="mono past-name">{{ past.name }}</span>
                <span class="past-dot" :class="past.rcode === 'NOERROR' ? 'good' : past.rcode === 'NXDOMAIN' ? 'warn' : 'bad'" :title="past.rcode" />
                <span class="dim past-at">{{ formatAgo(past.at) }}</span>
              </button>
            </li>
          </TransitionGroup>
          <p v-else class="dim none">Lookups you run are remembered in this browser.</p>
        </div>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.main { display: flex; flex-direction: column; gap: 16px; }
.ask { display: flex; gap: 8px; padding: 16px 16px 0; }
.ask-name { flex: 1; min-width: 0; }
/* A select renders no element of its own to carry this component's style scope, so its width is set through :deep. */
.ask :deep(.ask-type) { width: 128px; flex: none; }
.ask-help { margin: 0; padding: 10px 16px 14px; font-size: 12.5px; color: var(--qd-muted); }
.verdict { display: flex; gap: 12px; align-items: flex-start; padding: 16px; border-radius: var(--qd-radius) var(--qd-radius) 0 0; border-bottom: 1px solid var(--qd-border); }
.verdict.good { background: var(--qd-good-soft); }
.verdict.warn { background: var(--qd-warn-soft); }
.verdict.bad { background: var(--qd-bad-soft); }
.verdict-icon { width: 22px; height: 22px; flex: none; margin-top: 1px; }
.good .verdict-icon { color: var(--qd-good); }
.warn .verdict-icon { color: var(--qd-warn); }
.bad .verdict-icon { color: var(--qd-bad); }
.verdict-text { display: flex; flex-direction: column; gap: 2px; font-size: 13px; color: var(--qd-text-2); }
.verdict-text strong { font-size: 15px; color: var(--qd-text); }
.facts { display: grid; grid-template-columns: 2fr 1fr 1fr 1fr; gap: 12px; margin: 0; padding: 14px 16px; }
.facts div { min-width: 0; }
.facts dt { font-size: 11px; font-weight: 600; letter-spacing: .05em; text-transform: uppercase; color: var(--qd-muted); margin-bottom: 4px; }
.facts dd { margin: 0; display: flex; align-items: center; gap: 8px; color: var(--qd-text); min-height: 22px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.answers { border-top: 1px solid var(--qd-border); }
.answers .qd-table th:first-child, .answers .qd-table td:first-child { padding-left: 16px; }
.data { display: flex; align-items: center; gap: 6px; color: var(--qd-text); }
.data span { overflow: hidden; text-overflow: ellipsis; max-width: 420px; }
.next { display: flex; gap: 8px; flex-wrap: wrap; }
.history { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; position: relative; }
.history button { all: unset; box-sizing: border-box; display: flex; align-items: center; gap: 8px; width: 100%; height: 34px; padding: 0 6px; border-radius: 7px; cursor: pointer; font-size: 13px; transition: background-color .12s; }
.history button:hover { background: var(--qd-hover); }
.history button:focus-visible { outline: 2px solid var(--qd-accent); outline-offset: -2px; }
.past-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--qd-text); }
.past-dot { width: 7px; height: 7px; border-radius: 99px; flex: none; }
.past-dot.good { background: var(--qd-good); }
.past-dot.warn { background: var(--qd-warn-mark); }
.past-dot.bad { background: var(--qd-bad-mark); }
.past-at { font-size: 11.5px; white-space: nowrap; }
.none { margin: 4px 0 0; font-size: 13px; }
@media (max-width: 720px) {
  .ask { flex-wrap: wrap; }
  .ask-name { flex-basis: 100%; }
  .ask :deep(.ask-type) { flex: 1; }
  .facts { grid-template-columns: 1fr 1fr; }
}
</style>
