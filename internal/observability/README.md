# Integrated observability

Every DNS query creates a small in-memory event and contributes to cumulative process-lifetime metrics. An optional bounded queue writes batches to an embedded SQLite database; the DNS hot path never waits on the database. There are no mandatory Prometheus, Grafana, or broker services.

- Persistent queries use a dedicated `queries.sqlite` file in WAL mode, written by a single connection; management reads run on a separate read pool so heavy analytics never delay log flushes.
- Events are flushed once per second or at 512 events, whichever happens first.
- Memory events are bounded and counters are process-lifetime.
- Retention is time first: logged queries are kept for `QUILLDNS_LOG_RETENTION_DAYS` (default 7, 1–365) and then removed. `QUILLDNS_LOG_MAX_ROWS` (default 5,000,000, about 1 GB; 1,000–50,000,000) is the safety net behind it, so a busy resolver cannot outgrow its disk. Both are enforced by an hourly prune that deletes in small chunks between log flushes, so pruning never stalls logging.
- Retention can be changed while running (`Collector.SetRetention`, `PUT /api/v1/queries/retention`). A retention saved from the console is stored with the other settings and takes precedence over flags and environment until it is reset. A change is enforced immediately, and the file is compacted afterwards when that is cheap.
- `Collector.Purge` (`POST /api/v1/queries/purge`) removes logged queries on request: all of them, or those before a moment in time, optionally with the per-minute statistics for the same span. It walks id ranges in separate transactions so log flushes interleave, forgets every cached ranking and count, and rewrites the file to return the space when at least half of it is free and little data remains; otherwise the freed pages are reused by new queries. Lifetime counters are not touched.
- Each flush also adds to per-minute statistics (`query_minutes`: counts by source and outcome, plus a latency histogram) in the same transaction. They hold no names or client addresses, are kept for 90 days regardless of the row budget, and are what the dashboard charts and totals read. A database written by an older version is backfilled once at startup.
- During overload, log events may be dropped instead of delaying DNS; `dropped_logs` reports that condition.
- Client IP and hostname are sensitive operational data. Restrict access and backups appropriately.
- Privacy controls for query-name logging need further work.

## Native performance analytics

The summary exposes process-lifetime average latency, rolling p95/p99 latencies from the bounded in-memory event ring, and per-resolution-source mean latencies (local, cache, upstream). Percentiles are **not lifetime percentiles**.

The overview (`/api/v1/metrics/overview`) returns, for a selectable window, the totals for that window, the totals for the equally long window before it, and a chart series of fixed-width buckets including zero-query intervals: `1h` (60×1min), `6h` (72×5min), `24h` (96×15min), `7d` (84×2h) or `30d` (120×6h). Each bucket and each total carries counts by source, NXDOMAIN and failure counts, and average, p50, p95 and p99 latency estimated from the histogram. All of it is read from the per-minute statistics, so a window costs at most a few thousand small rows however many queries were logged. The newest bucket is still open.

Rankings (`/api/v1/metrics/tops`) aggregate the most queried names, busiest clients, record types, response codes and the names that most often fail over the same windows, with the number of distinct names and clients. They read the raw log through its row-id range for the window, are computed at most once per window at a time, and are served from a short-lived cache that refreshes in the background. One pass reads at most the newest 2,000,000 rows; `covered_since` reports how far back the result actually reaches when the row budget, retention or that cap cut the window short. Clients are grouped by host address — ephemeral source ports never split one machine across the ranking — and the summary splits non-NOERROR responses into `nxdomain` (normal negative answers) and `failures` (SERVFAIL, REFUSED, …), the way operators read DNS.

Resolver state (`/api/v1/metrics/resolver`) snapshots the response cache (entries plus hit, miss, and expired-or-evicted counters) and per-upstream forwarder health: request and error counts, cumulative and average latency, last error, and breaker state. The upstream breaker skips a forwarder after three consecutive exchange failures for 30 seconds, so a dead upstream stops taxing client queries with its full timeout.

Record usage (`/api/v1/records/usage`) counts, per name, the queries answered from local records in a window, with the time of the last one. It is derived from the log, so the DNS hot path pays nothing for it.

Query history (`/api/v1/queries`) is server-side paginated with keyset cursors and filterable by name/client substring (`q`, `name`, `client`), source, response code, record type and RFC3339 time range (`since`, `until`), in either sort direction. Page sizes are capped at 500; `count=1` adds the total matching rows. The same filters drive bounded CSV downloads via `/api/v1/queries/export` (50,000-row cap). All filters are parameterized SQL; search input is LIKE-escaped.

## Prometheus endpoint

`GET /metrics` (guarded like the API when OIDC is on) exposes the same telemetry in Prometheus text format, implemented with the standard library only — no client library, no extra services.

| Metric | Type | Meaning |
|:--|:--|:--|
| `quilldns_queries_total{source}` | counter | Queries answered, by `local` / `cache` / `upstream` |
| `quilldns_responses_total{rcode}` | counter | Responses by response code |
| `quilldns_query_errors_total` | counter | Non-NOERROR responses |
| `quilldns_query_duration_seconds` | histogram | Cumulative latency, 14 sub-millisecond-to-10s bounds |
| `quilldns_cache_{hits,misses,evictions}_total` | counter | Response-cache activity |
| `quilldns_cache_entries` / `_max_entries` | gauge | Cache occupancy and capacity |
| `quilldns_upstream_requests_total{upstream,result}` | counter | Forwarded exchanges, `result="ok"\|"error"` |
| `quilldns_upstream_latency_seconds_{sum,count}{upstream}` | counter | Cumulative upstream exchange latency |
| `quilldns_log_events_dropped_total` | counter | History events dropped under overload |
| `quilldns_uptime_seconds` / `quilldns_build_info` | gauge | Process age and build metadata; the `version` label carries the stamped build (`-ldflags`), `dev` when unset |

REST: `GET /api/v1/metrics/summary`, `GET /api/v1/metrics/overview?window=1h|6h|24h|7d|30d`, `GET /api/v1/metrics/trend?window=…`, `GET /api/v1/metrics/tops?window=…&limit=…`, `GET /api/v1/records/usage?window=…`, `GET /api/v1/metrics/resolver`, `GET /api/v1/queries`, `GET /api/v1/queries/export`, `GET /metrics`. The DNS lookup-testing endpoint also includes `duration_ms` for each requested test.
