<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useQueryCache } from '@pinia/colada'
import { useToast } from '@nuxt/ui/composables'
import { RECORD_TYPES, api, errorMessage, type DNSRecord, type NameUsage, type RecordInput, type RecordType } from '../../lib/api'
import { fqdn, isHostname, isIPv4, isIPv6, trim, zoneLine } from '../../lib/dns'
import { confirm } from '../../lib/confirm'
import { formatAgo, formatInt } from '../../lib/format'

// Create or edit one record. The form changes shape with the record type, so
// an MX record asks for a priority and an A record only for an address.
const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{
  /** The record being edited; absent when creating. */
  record?: DNSRecord
  /** Starting values for a new record (duplicate, "add here", query-log override). */
  preset?: Partial<RecordInput>
  usage?: NameUsage
  usageWindow?: string
}>()

const toast = useToast()
const cache = useQueryCache()

const TYPE_HELP: Record<RecordType, string> = {
  A: 'Points a name at an IPv4 address.',
  AAAA: 'Points a name at an IPv6 address.',
  CNAME: 'Makes a name an alias of another name. A name with a CNAME cannot hold other records.',
  TXT: 'Free-form text, used for verification strings, SPF and similar.',
  MX: 'Names the mail server that accepts mail for a domain.',
  SRV: 'Locates a service: target host and port, with priority and weight.',
  PTR: 'Maps a reverse-lookup name back to a hostname.',
  CAA: 'States which certificate authorities may issue certificates for a domain.'
}
const TTLS = [{ label: '1 min', value: 60 }, { label: '5 min', value: 300 }, { label: '1 hour', value: 3600 }, { label: '1 day', value: 86400 }]
const CAA_TAGS = ['issue', 'issuewild', 'iodef']

const blank = () => ({
  name: '', type: 'A' as RecordType, value: '', ttl: 300, enabled: true,
  priority: 10, weight: 0, port: 443, flags: 0, tag: 'issue', note: ''
})
const form = reactive(blank())
const submitted = ref(false)
const saving = ref(false)
const serverError = ref('')
const nameInput = ref<{ inputRef?: HTMLInputElement }>()

watch(open, async value => {
  if (!value) return
  const source = props.record ?? props.preset ?? {}
  Object.assign(form, blank(), source, { name: source.name ? trim(source.name) : '' })
  if (source.value && ['CNAME', 'MX', 'SRV', 'PTR'].includes(form.type)) form.value = trim(source.value)
  submitted.value = false
  serverError.value = ''
  await nextTick()
  // "Add a record in this group" starts with ".zone" so the cursor goes in front.
  const input = nameInput.value?.inputRef
  if (input && !props.record) {
    input.focus()
    if (form.name.startsWith('.')) input.setSelectionRange(0, 0)
  }
}, { immediate: true })

// A new record starts in the name field. An existing one is opened to be read
// first, so focus goes to the form itself: Tab then reaches the first field,
// and the close button does not sit highlighted next to the title.
const formElement = ref<HTMLFormElement>()
function placeFocus(event: Event) {
  event.preventDefault()
  if (props.record) formElement.value?.focus()
  else nameInput.value?.inputRef?.focus()
}

const isTarget = computed(() => ['CNAME', 'MX', 'SRV', 'PTR'].includes(form.type))
const valueLabel = computed(() => ({
  A: 'IPv4 address', AAAA: 'IPv6 address', CNAME: 'Target hostname', TXT: 'Text', MX: 'Mail server',
  SRV: 'Target hostname', PTR: 'Hostname', CAA: 'Value'
}[form.type]))
const valuePlaceholder = computed(() => ({
  A: '10.0.0.10', AAAA: 'fd00::10', CNAME: 'service.internal.example.com', TXT: 'v=spf1 include:example.com ~all',
  MX: 'mail.example.com', SRV: 'host.example.com', PTR: 'host.example.com', CAA: 'letsencrypt.org'
}[form.type]))

const errors = computed(() => {
  const out: Partial<Record<'name' | 'value' | 'ttl' | 'note', string>> = {}
  const name = form.name.trim()
  if (!name) out.name = 'Enter the hostname this record answers for'
  else if (!isHostname(name)) out.name = 'Use letters, digits and hyphens, separated by dots'
  const value = form.value.trim()
  if (!value) out.value = 'A value is required'
  else if (form.type === 'A' && !isIPv4(value)) out.value = 'Not an IPv4 address, e.g. 10.0.0.10'
  else if (form.type === 'AAAA' && !isIPv6(value)) out.value = 'Not an IPv6 address, e.g. fd00::10'
  else if (isTarget.value && !isHostname(value)) out.value = 'Not a valid hostname'
  else if (form.type === 'CNAME' && fqdn(value.toLowerCase()) === fqdn(name.toLowerCase())) out.value = 'A CNAME cannot point at itself'
  if (!Number.isInteger(form.ttl) || form.ttl < 1 || form.ttl > 86400) out.ttl = 'Between 1 and 86400 seconds'
  if (form.note.length > 200) out.note = 'At most 200 characters'
  return out
})
const shown = computed(() => submitted.value ? errors.value : {})
const valid = computed(() => Object.keys(errors.value).length === 0)

function payload(): RecordInput {
  const record: RecordInput = {
    name: fqdn(form.name.trim().toLowerCase()), type: form.type, ttl: form.ttl, enabled: form.enabled,
    value: isTarget.value ? fqdn(form.value.trim().toLowerCase()) : form.value.trim()
  }
  if (form.type === 'MX' || form.type === 'SRV') record.priority = Number(form.priority) || 0
  if (form.type === 'SRV') { record.weight = Number(form.weight) || 0; record.port = Number(form.port) || 0 }
  if (form.type === 'CAA') { record.flags = Number(form.flags) || 0; record.tag = form.tag }
  if (form.note.trim()) record.note = form.note.trim()
  return record
}
const preview = computed(() => zoneLine({ ...payload(), name: form.name.trim() ? payload().name : 'name.example.com.' }).replace(/\t/g, '  '))

async function save(another = false) {
  submitted.value = true
  serverError.value = ''
  if (!valid.value || saving.value) return
  saving.value = true
  try {
    const record = payload()
    const saved = props.record ? await api.updateRecord(props.record.id, record) : await api.createRecord(record)
    await cache.invalidateQueries({ key: ['records'] })
    toast.add({
      title: props.record ? 'Record saved' : 'Record created',
      description: trim(saved.name) + '  ' + saved.type + '  ' + saved.value,
      icon: 'i-lucide-circle-check', color: 'success'
    })
    if (another) {
      // Keep the type, TTL and the parent domain: the next record is usually a sibling.
      const parent = form.name.includes('.') ? form.name.slice(form.name.indexOf('.')) : ''
      Object.assign(form, { name: parent, value: '', note: '' })
      submitted.value = false
      await nextTick()
      nameInput.value?.inputRef?.focus()
      nameInput.value?.inputRef?.setSelectionRange(0, 0)
    } else {
      open.value = false
    }
  } catch (error) {
    serverError.value = errorMessage(error)
  } finally {
    saving.value = false
  }
}

async function remove() {
  if (!props.record) return
  const ok = await confirm({
    title: 'Delete this record?',
    description: trim(props.record.name) + ' ' + props.record.type + ' will stop being answered locally. Clients fall back to the upstream resolvers.',
    confirmLabel: 'Delete record', danger: true
  })
  if (!ok) return
  try {
    await api.deleteRecord(props.record.id)
    await cache.invalidateQueries({ key: ['records'] })
    toast.add({ title: 'Record deleted', description: trim(props.record.name), icon: 'i-lucide-trash-2', color: 'neutral' })
    open.value = false
  } catch (error) {
    serverError.value = errorMessage(error)
  }
}
</script>

<template>
  <USlideover
    v-model:open="open" :title="record ? 'Edit record' : 'Add DNS record'"
    :description="record ? trim(record.name) : 'Answer a name locally instead of asking the upstream resolvers.'"
    :ui="{ content: 'max-w-lg', body: 'p-0 sm:p-0', footer: 'justify-between' }"
    :content="{ onOpenAutoFocus: placeFocus }"
  >
    <template #body>
      <form id="record-form" ref="formElement" class="form" tabindex="-1" novalidate @submit.prevent="save(false)">
        <Transition name="fade">
          <div v-if="serverError" class="server-error" role="alert">
            <UIcon name="i-lucide-circle-alert" /><span>{{ serverError }}</span>
          </div>
        </Transition>

        <div class="field">
          <span class="qd-label">Type</span>
          <div class="types" role="radiogroup" aria-label="Record type">
            <button
              v-for="type in RECORD_TYPES" :key="type" type="button" role="radio" class="type mono"
              :class="{ on: form.type === type }" :aria-checked="form.type === type" @click="form.type = type"
            >{{ type }}</button>
          </div>
          <p class="help">{{ TYPE_HELP[form.type] }}</p>
        </div>

        <UFormField label="Name" :error="shown.name" help="The full hostname, for example app.internal.example.com" required>
          <UInput ref="nameInput" v-model="form.name" placeholder="service.internal.example.com" class="w-full mono" autocomplete="off" spellcheck="false" autocapitalize="off" />
        </UFormField>

        <div v-if="form.type === 'MX' || form.type === 'SRV'" class="row">
          <UFormField label="Priority" help="Lower is preferred"><UInput v-model.number="form.priority" type="number" min="0" max="65535" class="w-full" /></UFormField>
          <template v-if="form.type === 'SRV'">
            <UFormField label="Weight"><UInput v-model.number="form.weight" type="number" min="0" max="65535" class="w-full" /></UFormField>
            <UFormField label="Port"><UInput v-model.number="form.port" type="number" min="0" max="65535" class="w-full" /></UFormField>
          </template>
        </div>
        <div v-if="form.type === 'CAA'" class="row">
          <UFormField label="Tag"><USelect v-model="form.tag" :items="CAA_TAGS" class="w-full" /></UFormField>
          <UFormField label="Flags" help="0 unless critical"><UInput v-model.number="form.flags" type="number" min="0" max="255" class="w-full" /></UFormField>
        </div>

        <UFormField :label="valueLabel" :error="shown.value" required>
          <UTextarea v-if="form.type === 'TXT'" v-model="form.value" :placeholder="valuePlaceholder" :rows="3" autoresize class="w-full mono" spellcheck="false" />
          <UInput v-else v-model="form.value" :placeholder="valuePlaceholder" class="w-full mono" autocomplete="off" spellcheck="false" autocapitalize="off" />
        </UFormField>

        <UFormField label="TTL" :error="shown.ttl" help="How long clients may cache this answer. Short TTLs make changes take effect sooner.">
          <div class="ttl">
            <div class="ttl-presets">
              <button v-for="option in TTLS" :key="option.value" type="button" class="ttl-preset" :class="{ on: form.ttl === option.value }" @click="form.ttl = option.value">{{ option.label }}</button>
            </div>
            <UInput v-model.number="form.ttl" type="number" min="1" max="86400" class="ttl-input" aria-label="TTL in seconds">
              <template #trailing><span class="dim text-xs">sec</span></template>
            </UInput>
          </div>
        </UFormField>

        <UFormField label="Note" :error="shown.note" :hint="form.note.length + ' / 200'" help="Optional. Who owns this, or why it exists.">
          <UInput v-model="form.note" placeholder="e.g. Platform team · INFRA-1284" class="w-full" maxlength="200" />
        </UFormField>

        <USwitch v-if="record" v-model="form.enabled" label="Enabled" description="Disabled records are kept but not answered." />

        <div class="preview">
          <span class="qd-label">Zone file line</span>
          <code class="mono">{{ preview }}</code>
        </div>

        <dl v-if="record" class="meta">
          <div><dt>Last changed</dt><dd>{{ record.updated_at ? formatAgo(record.updated_at) : 'not recorded' }}</dd></div>
          <div v-if="usageWindow">
            <dt>Answered locally ({{ usageWindow }})</dt>
            <dd>{{ usage ? formatInt(usage.count) + ' times · last ' + formatAgo(usage.last_seen) : 'not in this window' }}</dd>
          </div>
          <div class="links">
            <RouterLink :to="{ path: '/queries', query: { name: record.name } }" class="qd-link">View queries</RouterLink>
            <RouterLink :to="{ path: '/lookup', query: { name: trim(record.name), type: record.type } }" class="qd-link">Test lookup</RouterLink>
          </div>
        </dl>
      </form>
    </template>
    <template #footer>
      <UButton v-if="record" color="error" variant="ghost" icon="i-lucide-trash-2" @click="remove">Delete</UButton>
      <span v-else />
      <div class="foot-actions">
        <UButton color="neutral" variant="ghost" @click="open = false">Cancel</UButton>
        <UButton v-if="!record" color="neutral" variant="outline" :disabled="saving" @click="save(true)">Create and add another</UButton>
        <UButton type="submit" form="record-form" :loading="saving">{{ record ? 'Save changes' : 'Create record' }}</UButton>
      </div>
    </template>
  </USlideover>
</template>

<style scoped>
.form:focus { outline: none; }
.form { display: flex; flex-direction: column; gap: 18px; padding: 20px 24px 28px; }
.field { display: flex; flex-direction: column; gap: 8px; }
.types { display: grid; grid-template-columns: repeat(8, 1fr); gap: 4px; padding: 3px; border-radius: 10px; background: var(--qd-hover); border: 1px solid var(--qd-border); }
.type {
  all: unset;
  cursor: pointer;
  text-align: center;
  height: 30px;
  line-height: 30px;
  border-radius: 7px;
  font-family: var(--font-mono);
  font-size: 12px;
  font-weight: 600;
  color: var(--qd-muted);
  transition: background-color .15s, color .15s, box-shadow .15s;
}
.type:hover { color: var(--qd-text); }
.type:focus-visible { outline: 2px solid var(--qd-accent); }
.type.on { background: var(--qd-panel); color: var(--qd-accent); box-shadow: 0 1px 3px rgba(15, 31, 51, .14); }
.help { margin: 0; font-size: 12.5px; color: var(--qd-muted); min-height: 36px; }
.row { display: grid; grid-template-columns: repeat(auto-fit, minmax(0, 1fr)); gap: 12px; }
.ttl { display: flex; gap: 8px; align-items: center; }
.ttl-presets { display: flex; flex: 1; padding: 2px; border-radius: 8px; background: var(--qd-hover); border: 1px solid var(--qd-border); }
.ttl-preset {
  all: unset;
  flex: 1;
  cursor: pointer;
  text-align: center;
  height: 26px;
  line-height: 26px;
  border-radius: 6px;
  font-size: 12px;
  font-weight: 600;
  color: var(--qd-muted);
  white-space: nowrap;
  transition: background-color .15s, color .15s;
}
.ttl-preset:hover { color: var(--qd-text); }
.ttl-preset:focus-visible { outline: 2px solid var(--qd-accent); }
.ttl-preset.on { background: var(--qd-panel); color: var(--qd-text); box-shadow: 0 1px 2px rgba(15, 31, 51, .12); }
.ttl-input { width: 116px; }
.preview { display: flex; flex-direction: column; gap: 6px; }
.preview code {
  display: block;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--qd-sunken);
  border: 1px solid var(--qd-border);
  color: var(--qd-text-2);
  font-size: 12px;
  white-space: pre;
  overflow-x: auto;
}
.server-error {
  display: flex;
  gap: 8px;
  align-items: flex-start;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--qd-bad-soft);
  color: var(--qd-bad);
  font-size: 13px;
  font-weight: 500;
}
.server-error :deep(.iconify) { width: 16px; height: 16px; margin-top: 2px; flex: none; }
.meta { margin: 0; padding-top: 16px; border-top: 1px solid var(--qd-border); display: flex; flex-direction: column; gap: 8px; font-size: 13px; }
.meta div { display: flex; justify-content: space-between; gap: 12px; }
.meta dt { color: var(--qd-muted); }
.meta dd { margin: 0; color: var(--qd-text); text-align: right; }
.meta .links { justify-content: flex-start; gap: 16px; padding-top: 4px; }
.foot-actions { display: flex; gap: 8px; flex-wrap: wrap; justify-content: flex-end; }
@media (max-width: 520px) {
  .types { grid-template-columns: repeat(4, 1fr); }
  .form { padding: 16px; }
}
</style>
