import { RECORD_TYPES, type DNSRecord, type RecordType } from './api'

// DNS naming helpers for the records page: how names are split into zones,
// ordered so related hosts sit together, and read from or written to the
// plain-text formats operators already keep their records in.

export const trim = (name: string) => name.length > 1 ? name.replace(/\.$/, '') : name
export const fqdn = (name: string) => name.endsWith('.') ? name : name + '.'

// Suffixes under which organisations register names, so "example.co.uk" is
// one zone rather than a child of "co.uk". Deliberately small: internal DNS
// rarely needs more, and a wrong guess only changes how rows are grouped.
const SECOND_LEVEL = new Set(['co', 'com', 'net', 'org', 'gov', 'edu', 'ac', 'or', 'ne', 'go'])

/** The zone a name is filed under; '' for single-label names such as "printer". */
export function zoneOf(name: string): string {
  const labels = trim(name).split('.')
  if (labels.length < 2) return ''
  const tld = labels[labels.length - 1]
  const second = labels[labels.length - 2]
  const take = labels.length >= 3 && tld.length === 2 && SECOND_LEVEL.has(second) ? 3 : 2
  return labels.slice(-take).join('.')
}

/**
 * Order names by hierarchy instead of by spelling: compare from the root
 * label inward, so everything under prod.server.example.com is adjacent and
 * a parent sorts directly above its children.
 */
export function compareNames(a: string, b: string): number {
  const left = trim(a).split('.').reverse()
  const right = trim(b).split('.').reverse()
  for (let i = 0; i < Math.min(left.length, right.length); i++) {
    if (left[i] !== right[i]) return left[i].localeCompare(right[i], 'en', { numeric: true })
  }
  return left.length - right.length
}

const typeOrder = new Map<string, number>(RECORD_TYPES.map((type, index) => [type, index]))
export const compareTypes = (a: string, b: string) => (typeOrder.get(a) ?? 99) - (typeOrder.get(b) ?? 99)

/** IP addresses order numerically; everything else alphabetically. */
export function compareValues(a: string, b: string): number {
  return a.localeCompare(b, 'en', { numeric: true })
}

/** The record data as it would appear in a zone file. */
export function rdata(record: Pick<DNSRecord, 'type' | 'value' | 'priority' | 'weight' | 'port' | 'flags' | 'tag'>): string {
  switch (record.type) {
    case 'MX': return (record.priority ?? 0) + ' ' + record.value
    case 'SRV': return [record.priority ?? 0, record.weight ?? 0, record.port ?? 0, record.value].join(' ')
    case 'CAA': return (record.flags ?? 0) + ' ' + (record.tag || 'issue') + ' "' + record.value + '"'
    case 'TXT': return '"' + record.value.replace(/"/g, '\\"') + '"'
    default: return record.value
  }
}

export const zoneLine = (record: Pick<DNSRecord, 'name' | 'ttl' | 'type' | 'value' | 'priority' | 'weight' | 'port' | 'flags' | 'tag'>) =>
  [fqdn(record.name || 'name'), record.ttl, 'IN', record.type, rdata(record)].join('\t')

// ---- Grouping ---------------------------------------------------------------

export interface TreeGroup {
  kind: 'group'
  key: string
  /** Full domain this group covers, without the trailing dot ('' = single-label names). */
  domain: string
  /** The part of the domain not already shown by the parent group. */
  label: string
  depth: number
  records: DNSRecord[]
}
export interface TreeRecord {
  kind: 'record'
  key: string
  record: DNSRecord
  depth: number
  /** The leading labels that distinguish the name inside its group. */
  head: string
  /** The remainder, already shown by the group header. */
  tail: string
}
export type TreeRow = TreeGroup | TreeRecord

interface Node {
  domain: string
  children: Map<string, Node>
  records: DNSRecord[]
  /** Number of distinct names with records at or below this node. */
  names: number
}

/**
 * Lay records out as a tree of zones and sub-domains. A sub-domain gets its
 * own collapsible group only when at least two different names live under
 * it; a lone branch is folded into its row, so the tree never nests deeper
 * than the data needs.
 */
export function buildTree(records: DNSRecord[], collapsed: ReadonlySet<string>): TreeRow[] {
  const zones = new Map<string, Node>()
  for (const record of records) {
    const zone = zoneOf(record.name)
    let node: Node = zones.get(zone) ?? { domain: zone, children: new Map(), records: [], names: 0 }
    zones.set(zone, node)
    const name = trim(record.name)
    const extra = zone && name !== zone ? name.slice(0, -zone.length - 1).split('.').reverse() : zone ? [] : [name]
    for (const label of extra) {
      let child: Node | undefined = node.children.get(label)
      if (!child) {
        child = { domain: node.domain ? label + '.' + node.domain : label, children: new Map(), records: [], names: 0 }
        node.children.set(label, child)
      }
      node = child
    }
    node.records.push(record)
  }
  const count = (node: Node): number => {
    node.names = node.records.length ? 1 : 0
    for (const child of node.children.values()) node.names += count(child)
    return node.names
  }
  const all = (node: Node): DNSRecord[] => {
    const out = [...node.records]
    for (const child of node.children.values()) out.push(...all(child))
    return out
  }
  const rows: TreeRow[] = []
  const byType = (a: DNSRecord, b: DNSRecord) => compareTypes(a.type, b.type) || compareValues(a.value, b.value)
  const emitRecords = (node: Node, group: string, depth: number) => {
    const name = node.domain
    const head = group && name !== group ? name.slice(0, -group.length - 1) : ''
    for (const record of [...node.records].sort(byType)) {
      rows.push({ kind: 'record', key: record.id, record, depth, head: head || name, tail: head ? '.' + group : '' })
    }
  }
  // Emits everything below a group: records at the group's own name first,
  // then each branch as either a nested group or folded rows.
  const walk = (node: Node, group: string, depth: number, root: boolean) => {
    if (root) emitRecords(node, group, depth)
    const children = [...node.children.values()].sort((a, b) => compareNames(a.domain, b.domain))
    for (const child of children) {
      if (child.names >= 2) {
        const key = 'g:' + child.domain
        rows.push({
          kind: 'group', key, domain: child.domain, depth,
          label: child.domain.slice(0, -group.length - 1), records: all(child)
        })
        if (!collapsed.has(key)) walk(child, child.domain, depth + 1, true)
      } else {
        emitRecords(child, group, depth)
        walk(child, group, depth, false)
      }
    }
  }
  // Forward zones first, alphabetically; reverse-lookup zones after them, and
  // names without a domain last: the order people look for things in.
  const rank = (domain: string) => domain === '' ? 2 : /(^|\.)(in-addr|ip6)\.arpa$/.test(domain) ? 1 : 0
  const ordered = [...zones.values()].sort((a, b) => rank(a.domain) - rank(b.domain) || compareNames(a.domain, b.domain))
  for (const zone of ordered) {
    count(zone)
    const key = 'z:' + zone.domain
    rows.push({ kind: 'group', key, domain: zone.domain, label: zone.domain || 'Single-label names', depth: 0, records: all(zone) })
    if (collapsed.has(key)) continue
    if (zone.domain === '') {
      for (const child of [...zone.children.values()].sort((a, b) => compareNames(a.domain, b.domain))) emitRecords(child, '', 1)
    } else {
      walk(zone, zone.domain, 1, true)
    }
  }
  return rows
}

/** Group records by what they point at: "everything that resolves to 10.0.0.5". */
export function buildTargets(records: DNSRecord[], collapsed: ReadonlySet<string>): TreeRow[] {
  const targets = new Map<string, DNSRecord[]>()
  for (const record of records) {
    const list = targets.get(record.value)
    if (list) list.push(record)
    else targets.set(record.value, [record])
  }
  const rows: TreeRow[] = []
  const byName = (a: DNSRecord, b: DNSRecord) => compareNames(a.name, b.name) || compareTypes(a.type, b.type)
  const emit = (list: DNSRecord[]) => {
    for (const record of list) rows.push({ kind: 'record', key: record.id, record, depth: 1, head: trim(record.name), tail: '' })
  }
  // The point of this view is to see what shares a target, so those come
  // first as groups; a target used by one record would be a header for a
  // single row, and all of them are listed together at the end instead.
  const ordered = [...targets.entries()].sort((a, b) => b[1].length - a[1].length || compareValues(a[0], b[0]))
  const shared = ordered.filter(([, list]) => list.length > 1)
  const single = ordered.filter(([, list]) => list.length === 1).map(([, list]) => list[0])
  for (const [target, list] of shared) {
    const key = 't:' + target
    rows.push({ kind: 'group', key, domain: target, label: trim(target), depth: 0, records: list })
    if (!collapsed.has(key)) emit([...list].sort(byName))
  }
  if (single.length) {
    if (!shared.length) {
      emit(single.sort(byName))
    } else {
      rows.push({ kind: 'group', key: 't:', domain: '', label: 'Targets used by one record', depth: 0, records: single })
      if (!collapsed.has('t:')) emit(single.sort((a, b) => compareValues(a.value, b.value) || byName(a, b)))
    }
  }
  return rows
}

// ---- Import and export ------------------------------------------------------

export interface ParsedRecord {
  line: number
  source: string
  record?: Omit<DNSRecord, 'id' | 'enabled' | 'updated_at'>
  error?: string
}

const IPV4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/
const NAME = /^(\*\.)?([a-z0-9_]([a-z0-9-]*[a-z0-9])?\.)*[a-z0-9_]([a-z0-9-]*[a-z0-9])?\.?$/i

export const isIPv4 = (value: string) => IPV4.test(value)
export const isIPv6 = (value: string) => value.includes(':') && /^[0-9a-f:.]+$/i.test(value)
export const isHostname = (value: string) => value.length <= 255 && NAME.test(value) && !value.startsWith('*')

const isType = (value: string): value is RecordType => (RECORD_TYPES as readonly string[]).includes(value)
const unquote = (value: string) => value.replace(/^"(.*)"$/s, '$1').replace(/"\s+"/g, '').replace(/\\"/g, '"')

function fromFields(name: string, type: RecordType, ttl: number, rest: string[]): ParsedRecord['record'] | string {
  const base = { name: fqdn(name.toLowerCase()), type, ttl, value: '' }
  if (!isHostname(name)) return 'Not a valid hostname: ' + name
  if (!rest.length) return 'Missing value'
  switch (type) {
    case 'A':
      return isIPv4(rest[0]) ? { ...base, value: rest[0] } : 'Not an IPv4 address: ' + rest[0]
    case 'AAAA':
      return isIPv6(rest[0]) ? { ...base, value: rest[0] } : 'Not an IPv6 address: ' + rest[0]
    case 'CNAME':
    case 'PTR':
      return isHostname(rest[0]) ? { ...base, value: fqdn(rest[0].toLowerCase()) } : 'Not a valid target: ' + rest[0]
    case 'MX':
      if (rest.length < 2 || !/^\d+$/.test(rest[0])) return 'MX needs a priority and a mail host'
      return { ...base, priority: Number(rest[0]), value: fqdn(rest[1].toLowerCase()) }
    case 'SRV':
      if (rest.length < 4 || rest.slice(0, 3).some(part => !/^\d+$/.test(part))) return 'SRV needs priority, weight, port and target'
      return { ...base, priority: Number(rest[0]), weight: Number(rest[1]), port: Number(rest[2]), value: fqdn(rest[3].toLowerCase()) }
    case 'CAA':
      if (rest.length < 3 || !/^\d+$/.test(rest[0])) return 'CAA needs flags, a tag and a value'
      return { ...base, flags: Number(rest[0]), tag: rest[1].toLowerCase(), value: unquote(rest.slice(2).join(' ')) }
    case 'TXT':
      return { ...base, value: unquote(rest.join(' ')) }
  }
}

/**
 * Read records from pasted text. Understands a QuillDNS JSON export, hosts
 * file lines ("10.0.0.5 db db.internal") and zone-style lines
 * ("db.internal. 300 IN A 10.0.0.5", or just "db.internal A 10.0.0.5").
 */
export function parseRecords(text: string, defaultTTL = 300): ParsedRecord[] {
  const trimmed = text.trim()
  if (!trimmed) return []
  if (trimmed.startsWith('[') || trimmed.startsWith('{')) {
    try {
      const parsed = JSON.parse(trimmed)
      const list: unknown[] = Array.isArray(parsed) ? parsed : parsed.data ?? parsed.records ?? []
      return list.map((item, index) => {
        const entry = item as Partial<DNSRecord>
        const source = JSON.stringify(item)
        const type = String(entry.type ?? '').toUpperCase()
        if (!entry.name || !isType(type) || entry.value === undefined) return { line: index + 1, source, error: 'Needs name, type and value' }
        const record: NonNullable<ParsedRecord['record']> = { name: fqdn(String(entry.name).toLowerCase()), type, value: String(entry.value), ttl: Number(entry.ttl) || defaultTTL }
        for (const key of ['priority', 'weight', 'port', 'flags'] as const) if (typeof entry[key] === 'number') record[key] = entry[key]
        if (entry.tag) record.tag = String(entry.tag)
        if (entry.note) record.note = String(entry.note)
        return { line: index + 1, source, record }
      })
    } catch {
      return [{ line: 1, source: trimmed.slice(0, 80), error: 'This looks like JSON but does not parse' }]
    }
  }
  const out: ParsedRecord[] = []
  trimmed.split(/\r?\n/).forEach((raw, index) => {
    // Comments start with # or ; outside of a quoted TXT value.
    const source = raw.replace(/^((?:[^"#;]|"[^"]*")*)[#;].*$/, '$1').trim()
    if (!source || source.startsWith('$')) return
    const fields = source.split(/\s+/)
    const line = index + 1
    if (isIPv4(fields[0]) || isIPv6(fields[0])) {
      const type: RecordType = isIPv4(fields[0]) ? 'A' : 'AAAA'
      if (fields.length < 2) return void out.push({ line, source, error: 'Missing hostname' })
      for (const host of fields.slice(1)) {
        const result = fromFields(host, type, defaultTTL, [fields[0]])
        out.push(typeof result === 'string' ? { line, source, error: result } : { line, source, record: result })
      }
      return
    }
    let cursor = 1
    let ttl = defaultTTL
    if (/^\d+$/.test(fields[cursor] ?? '')) ttl = Number(fields[cursor++])
    if ((fields[cursor] ?? '').toUpperCase() === 'IN') cursor++
    if (/^\d+$/.test(fields[cursor] ?? '')) ttl = Number(fields[cursor++])
    const type = (fields[cursor] ?? '').toUpperCase()
    if (!isType(type)) return void out.push({ line, source, error: type ? 'Unsupported record type: ' + type : 'Expected: name TYPE value' })
    if (ttl < 1 || ttl > 86400) return void out.push({ line, source, error: 'TTL must be between 1 and 86400' })
    const result = fromFields(fields[0], type, ttl, fields.slice(cursor + 1))
    out.push(typeof result === 'string' ? { line, source, error: result } : { line, source, record: result })
  })
  return out
}

/** Two records are the same answer when name, type and data all match. */
export const recordIdentity = (record: Pick<DNSRecord, 'name' | 'type' | 'value' | 'priority' | 'weight' | 'port'>) =>
  [fqdn(record.name), record.type, record.value, record.priority ?? 0, record.weight ?? 0, record.port ?? 0].join('|')

export function exportRecords(records: DNSRecord[], format: 'json' | 'zone' | 'hosts'): string {
  const sorted = [...records].sort((a, b) => compareNames(a.name, b.name) || compareTypes(a.type, b.type))
  if (format === 'json') {
    return JSON.stringify(sorted.map(({ id: _id, updated_at: _at, ...rest }) => rest), null, 2) + '\n'
  }
  if (format === 'hosts') {
    return sorted.filter(record => record.enabled && (record.type === 'A' || record.type === 'AAAA'))
      .map(record => record.value + '\t' + trim(record.name)).join('\n') + '\n'
  }
  return sorted.map(record => (record.enabled ? '' : '; disabled: ') + zoneLine(record) + (record.note ? '\t; ' + record.note : '')).join('\n') + '\n'
}

export function download(filename: string, text: string, mime = 'text/plain') {
  const url = URL.createObjectURL(new Blob([text], { type: mime + ';charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
