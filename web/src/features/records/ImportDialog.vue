<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useQueryCache } from '@pinia/colada'
import { useToast } from '@nuxt/ui/composables'
import { api, errorMessage, type DNSRecord } from '../../lib/api'
import { parseRecords, rdata, recordIdentity, trim } from '../../lib/dns'
import { formatTTL } from '../../lib/format'

// Bulk import: paste or upload records, see exactly what will be created, and
// apply them in one atomic batch. Nothing is written until the preview is confirmed.
const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ existing: DNSRecord[] }>()

const toast = useToast()
const cache = useQueryCache()
const text = ref('')
const ttl = ref(300)
const saving = ref(false)
const serverError = ref('')
watch(open, value => { if (value) { text.value = ''; serverError.value = '' } })

const example = [
  '# hosts file',
  '10.0.0.5   app.internal.example.com',
  '',
  '# zone file, or just: name TYPE value',
  'api.internal.example.com.  300  IN  A      10.0.0.8',
  'status.internal.example.com    CNAME  app.internal.example.com'
].join('\n')

const rows = computed(() => {
  const known = new Set(props.existing.map(recordIdentity))
  const seen = new Set<string>()
  return parseRecords(text.value, ttl.value || 300).map(parsed => {
    if (!parsed.record) return { ...parsed, status: 'invalid' as const }
    const identity = recordIdentity(parsed.record)
    if (known.has(identity)) return { ...parsed, status: 'exists' as const }
    if (seen.has(identity)) return { ...parsed, status: 'repeat' as const }
    seen.add(identity)
    return { ...parsed, status: 'new' as const }
  })
})
const fresh = computed(() => rows.value.filter(row => row.status === 'new'))
const counts = computed(() => ({
  new: fresh.value.length,
  skipped: rows.value.filter(row => row.status === 'exists' || row.status === 'repeat').length,
  invalid: rows.value.filter(row => row.status === 'invalid').length
}))
const statusLabel = { new: 'New', exists: 'Already exists', repeat: 'Repeated', invalid: 'Invalid' }
const statusTone = { new: 'good', exists: '', repeat: '', invalid: 'bad' }

async function upload(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0]
  if (file) text.value = await file.text()
  ;(event.target as HTMLInputElement).value = ''
}

async function run() {
  if (!fresh.value.length || saving.value) return
  saving.value = true
  serverError.value = ''
  try {
    const result = await api.batchRecords({ create: fresh.value.map(row => row.record!) })
    await cache.invalidateQueries({ key: ['records'] })
    toast.add({ title: 'Imported ' + result.created + ' record' + (result.created === 1 ? '' : 's'), icon: 'i-lucide-circle-check', color: 'success' })
    open.value = false
  } catch (error) {
    serverError.value = errorMessage(error)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <UModal
    v-model:open="open" title="Import records"
    description="Paste a hosts file, zone file lines or a QuillDNS JSON export. Records are created together, or not at all."
    :ui="{ content: 'max-w-3xl', footer: 'justify-between' }"
  >
    <template #body>
      <div class="import">
        <UTextarea v-model="text" :rows="7" :placeholder="example" class="w-full mono" spellcheck="false" autofocus aria-label="Records to import" />
        <div class="options">
          <label class="file">
            <input type="file" accept=".txt,.json,.zone,.hosts,text/plain,application/json" @change="upload">
            <UIcon name="i-lucide-file-up" />Choose a file
          </label>
          <label class="default-ttl">Default TTL
            <UInput v-model.number="ttl" type="number" min="1" max="86400" size="sm" class="w-24" /><span class="dim">seconds</span>
          </label>
        </div>
        <div v-if="serverError" class="server-error" role="alert"><UIcon name="i-lucide-circle-alert" />{{ serverError }}</div>
        <div v-if="rows.length" class="preview">
          <div class="qd-table-wrap">
            <table class="qd-table">
              <thead><tr><th class="shrink">Line</th><th>Name</th><th>Type</th><th>Value</th><th class="right">TTL</th><th>Result</th></tr></thead>
              <tbody>
                <tr v-for="(row, index) in rows" :key="index" :class="{ faded: row.status !== 'new' }">
                  <td class="num dim">{{ row.line }}</td>
                  <template v-if="row.record">
                    <td class="mono">{{ trim(row.record.name) }}</td>
                    <td class="mono">{{ row.record.type }}</td>
                    <td class="mono value">{{ rdata(row.record) }}</td>
                    <td class="right num">{{ formatTTL(row.record.ttl) }}</td>
                  </template>
                  <td v-else colspan="4" class="rejected"><span class="mono">{{ row.source }}</span><span class="reason">{{ row.error }}</span></td>
                  <td><span class="qd-chip" :class="statusTone[row.status]">{{ statusLabel[row.status] }}</span></td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </template>
    <template #footer>
      <span class="summary">
        <template v-if="rows.length">
          <strong>{{ counts.new }}</strong> to create
          <template v-if="counts.skipped"> · {{ counts.skipped }} skipped</template>
          <template v-if="counts.invalid"> · <span class="bad">{{ counts.invalid }} invalid</span></template>
        </template>
      </span>
      <div class="flex gap-2">
        <UButton color="neutral" variant="ghost" @click="open = false">Cancel</UButton>
        <UButton :disabled="!counts.new" :loading="saving" icon="i-lucide-upload" @click="run">
          Import {{ counts.new || '' }} record{{ counts.new === 1 ? '' : 's' }}
        </UButton>
      </div>
    </template>
  </UModal>
</template>

<style scoped>
.import { display: flex; flex-direction: column; gap: 12px; }
.options { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; font-size: 13px; color: var(--qd-text-2); }
.file { display: inline-flex; align-items: center; gap: 6px; padding: 5px 10px; border: 1px solid var(--qd-border); border-radius: 8px; cursor: pointer; font-weight: 500; transition: background-color .12s; }
.file:hover { background: var(--qd-hover); }
.file:focus-within { outline: 2px solid var(--qd-accent); }
.file input { position: absolute; opacity: 0; width: 1px; height: 1px; }
.default-ttl { display: inline-flex; align-items: center; gap: 8px; }
.preview { border: 1px solid var(--qd-border); border-radius: 10px; overflow: hidden; max-height: 300px; overflow-y: auto; }
.value { max-width: 260px; overflow: hidden; text-overflow: ellipsis; }
.faded td:not(:last-child):not(.rejected) { opacity: .55; }
.rejected { white-space: normal; padding-top: 6px; padding-bottom: 6px; }
.rejected .mono { display: block; color: var(--qd-muted); overflow-wrap: anywhere; }
.rejected .reason { display: block; margin-top: 1px; font-size: 12px; color: var(--qd-bad); }
.summary { font-size: 13px; color: var(--qd-muted); }
.summary strong { color: var(--qd-text); }
.bad { color: var(--qd-bad); font-weight: 600; }
.server-error { display: flex; gap: 8px; align-items: center; padding: 10px 12px; border-radius: 8px; background: var(--qd-bad-soft); color: var(--qd-bad); font-size: 13px; font-weight: 500; }
</style>
