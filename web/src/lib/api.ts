// Typed client for the QuillDNS HTTP API. Every request goes through request(),
// so timeouts, credentials and error messages behave the same everywhere.

export const RECORD_TYPES = ['A', 'AAAA', 'CNAME', 'TXT', 'MX', 'SRV', 'PTR', 'CAA'] as const
export type RecordType = typeof RECORD_TYPES[number]

export interface DNSRecord {
  id: string
  /** Fully qualified, lower case, with the trailing dot. */
  name: string
  type: RecordType
  value: string
  ttl: number
  enabled: boolean
  priority?: number
  weight?: number
  port?: number
  flags?: number
  tag?: string
  note?: string
  updated_at?: string
}
export type RecordInput = Omit<DNSRecord, 'id' | 'updated_at'>

export interface BatchRequest {
  create?: (Omit<RecordInput, 'enabled'> & { enabled?: boolean })[]
  update?: DNSRecord[]
  delete?: string[]
}
export interface BatchResult { created: number, updated: number, deleted: number }

export interface NameUsage { count: number, last_seen: string }
export interface RecordUsage {
  window: string
  data: Record<string, NameUsage>
  covered_since?: string
}

export interface QueryEvent {
  id?: number
  time: string
  name: string
  type: string
  client: string
  source: string
  rcode: string
  duration_ms: number
}
export interface QueryLogPage {
  data: QueryEvent[]
  next_cursor?: number
  total?: number
}
export interface QueryLogFilter {
  q?: string
  name?: string
  client?: string
  source?: string
  rcode?: string
  type?: string
  since?: string
  until?: string
  sort?: 'asc' | 'desc'
  cursor?: number
  limit?: number
  count?: boolean
}

export interface TopEntry { value: string, count: number }
export interface ProblemEntry { name: string, rcode: string, count: number }
export interface Tops {
  domains: TopEntry[]
  clients: TopEntry[]
  types: TopEntry[]
  rcodes: TopEntry[]
  problems: ProblemEntry[]
  queries: number
  unique_domains: number
  unique_clients: number
  covered_since?: string
}

export interface TrendPoint {
  time: string
  queries: number
  average_latency_ms: number
  p50_latency_ms: number
  p95_latency_ms: number
  p99_latency_ms: number
  local: number
  cache: number
  upstream: number
  nxdomain: number
  failures: number
}
export interface WindowStats {
  queries: number
  local: number
  cache: number
  upstream: number
  nxdomain: number
  failures: number
  average_latency_ms: number
  p50_latency_ms: number
  p95_latency_ms: number
  p99_latency_ms: number
  local_avg_latency_ms: number
  cache_avg_latency_ms: number
  upstream_avg_latency_ms: number
}
export interface Overview {
  window: string
  bucket_seconds: number
  start: string
  end: string
  current: WindowStats
  previous: WindowStats
  series: TrendPoint[]
}

export interface CacheStats { entries: number, max: number, hits: number, misses: number, evictions: number }
export interface UpstreamHealth {
  address: string
  requests: number
  errors: number
  avg_latency_ms: number
  latency_sum_ms: number
  status: 'healthy' | 'failing' | 'cooling'
  last_error?: string
  last_error_at?: string
}
export interface ResolverHealth { cache: CacheStats, upstreams: UpstreamHealth[] }

export interface Summary {
  queries: number
  dropped_logs: number
}

export interface SystemInfo {
  version: string
  go_version: string
  started_at: string
  uptime_seconds: number
  runtime: {
    dns_listen: string
    http_listen: string
    allow_networks: string[] | null
    data_path: string
    auth_mode: string
  }
  records: number
  query_log: QueryLogInfo
}

export interface LogRetention { retention_days: number, max_rows: number }

export interface QueryLogInfo extends LogRetention {
  rows: number
  oldest?: string
  /** Size of the log file on disk, including space freed by retention and not yet reused. */
  size_bytes: number
  /** The part of the file that holds data. */
  data_bytes: number
  persistent: boolean
  /** "console" when saved from the settings page, "startup" when it comes from flags, environment or defaults. */
  retention_source: 'console' | 'startup'
  startup: LogRetention
  limits: { min_days: number, max_days: number, min_rows: number, max_rows: number }
}

export interface PurgeRequest { all?: boolean, older_than_days?: number, statistics?: boolean }
export interface PurgeResult { deleted: number, statistics_cleared: boolean, compacted: boolean, query_log: QueryLogInfo }

export interface LookupResult {
  name: string
  type: string
  source: string
  rcode: string
  answers: string[]
  duration_ms: number
}

export interface Session {
  mode?: string
  authenticated: boolean
  email?: string
  subject?: string
}

/** An API failure. status is 0 when the server could not be reached at all. */
export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message)
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response
  try {
    response = await fetch('/api/v1' + path, {
      ...init,
      signal: init?.signal ?? AbortSignal.timeout(20000),
      headers: { 'Content-Type': 'application/json', ...init?.headers },
      credentials: 'same-origin'
    })
  } catch (cause) {
    const timedOut = cause instanceof DOMException && cause.name === 'TimeoutError'
    throw new ApiError(timedOut ? 'The server took too long to answer' : 'Cannot reach the QuillDNS server', 0)
  }
  if (response.status === 401) signIn()
  if (!response.ok) {
    const body = await response.json().catch(() => ({}))
    throw new ApiError(body.error ?? 'Request failed (' + response.status + ')', response.status)
  }
  return (response.status === 204 ? undefined : response.json()) as T
}

/**
 * Sends the browser to sign in when the session is missing or has expired,
 * coming back to this page afterwards. Only an enabled sign-in answers 401.
 */
function signIn() {
  const here = window.location.pathname + window.location.search
  window.location.assign('/login' + (here === '/' ? '' : '?next=' + encodeURIComponent(here)))
}

/** The page to open after signing in: a path on this site, never another one. */
export function safeNext(next: string | null): string {
  return next && next.startsWith('/') && !next.startsWith('//') && !next.startsWith('/\\') ? next : '/'
}

function search(params: Record<string, string | number | boolean | undefined>, skip: string[] = []): string {
  const out = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (skip.includes(key) || value === undefined || value === '' || value === false) continue
    out.set(key, value === true ? '1' : String(value))
  }
  return out.toString()
}

const json = (method: string, body: unknown): RequestInit => ({ method, body: JSON.stringify(body) })

/** The fields the API accepts when writing one record. */
export function recordInput(record: RecordInput | DNSRecord): RecordInput {
  const { name, type, value, ttl, enabled, priority, weight, port, flags, tag, note } = record
  return { name, type, value, ttl, enabled, priority, weight, port, flags, tag, note }
}

export const api = {
  health: () => request<{ status: string, version: string }>('/health'),
  system: () => request<SystemInfo>('/system'),
  session: () => request<Session>('/session'),
  login: async (password: string) => {
    let response: Response
    try {
      response = await fetch('/auth/login', {
        method: 'POST', body: JSON.stringify({ password }), credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' }, signal: AbortSignal.timeout(20000)
      })
    } catch {
      throw new ApiError('Cannot reach the QuillDNS server', 0)
    }
    if (!response.ok) {
      const body = await response.json().catch(() => ({}))
      throw new ApiError(body.error ?? 'Sign-in failed (' + response.status + ')', response.status)
    }
  },
  logout: async () => {
    const response = await fetch('/auth/logout', { method: 'POST', credentials: 'same-origin' })
    if (!response.ok) throw new ApiError('Unable to sign out', response.status)
  },

  records: () => request<{ data: DNSRecord[] }>('/records'),
  createRecord: (record: RecordInput) => request<DNSRecord>('/records', json('POST', recordInput(record))),
  updateRecord: (id: string, record: RecordInput) =>
    request<DNSRecord>('/records/' + encodeURIComponent(id), json('PUT', recordInput(record))),
  deleteRecord: (id: string) => request<void>('/records/' + encodeURIComponent(id), { method: 'DELETE' }),
  batchRecords: (batch: BatchRequest) => request<BatchResult>('/records/batch', json('POST', batch)),
  recordUsage: (window: string) => request<RecordUsage>('/records/usage?' + search({ window })),

  overview: (window: string) => request<Overview>('/metrics/overview?' + search({ window })),
  tops: (window: string, limit = 10) => request<{ window: string, data: Tops }>('/metrics/tops?' + search({ window, limit })),
  resolver: () => request<ResolverHealth>('/metrics/resolver'),
  summary: () => request<Summary>('/metrics/summary'),

  queries: (filter: QueryLogFilter = {}) => request<QueryLogPage>('/queries?' + search({ ...filter })),
  queriesExportPath: (filter: QueryLogFilter = {}) =>
    '/api/v1/queries/export?' + search({ ...filter }, ['cursor', 'count', 'limit']),

  setRetention: (retention: LogRetention) => request<QueryLogInfo>('/queries/retention', json('PUT', retention)),
  resetRetention: () => request<QueryLogInfo>('/queries/retention', { method: 'DELETE' }),
  // Removing tens of millions of rows takes a while; give it far longer than an ordinary call.
  purgeQueries: (purge: PurgeRequest) =>
    request<PurgeResult>('/queries/purge', { ...json('POST', purge), signal: AbortSignal.timeout(600000) }),

  lookup: (name: string, type: string) => request<LookupResult>('/dns/resolve', json('POST', { name, type })),
  flushCache: () => request<{ flushed: number }>('/cache/flush', { method: 'POST' }),
  upstreams: () => request<{ data: string[] }>('/upstreams'),
  setUpstreams: (addresses: string[]) => request<{ data: string[] }>('/upstreams', json('PUT', { addresses }))
}

export const errorMessage = (error: unknown) => error instanceof Error ? error.message : 'Something went wrong'
