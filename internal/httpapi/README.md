# HTTP management API

The HTTP transport validates JSON and orchestrates Records, Settings, Resolution and Observability. It does not implement DNS business invariants.

| Method | Endpoint | Purpose |
|---|---|---|
| GET | /api/v1/health | Liveness |
| GET/POST | /api/v1/records | List/create records |
| PUT/DELETE | /api/v1/records/{id} | Edit/delete records |
| POST | /api/v1/records/batch | Create, replace and delete many records as one atomic change |
| GET | /api/v1/records/usage | Local answers per record name over a window |
| GET/PUT | /api/v1/upstreams | View and change live upstream resolvers |
| GET | /api/v1/queries | Paginated, filterable persistent query history |
| GET | /api/v1/queries/export | CSV download of filtered history (50,000-row cap) |
| POST | /api/v1/queries/purge | Remove logged queries now: `{"all":true}`, `{"older_than_days":7}` or `{"before":"<RFC 3339 time>"}`, optionally with `"statistics":true` |
| PUT | /api/v1/queries/retention | Save and apply the log retention: `{"retention_days":7,"max_rows":5000000}` |
| DELETE | /api/v1/queries/retention | Forget the saved retention and return to the startup configuration |
| GET | /api/v1/metrics/summary | Built-in process counters |
| GET | /api/v1/metrics/overview | Window totals, the previous window's totals and the chart series (`window=1h`, `6h`, `24h` default, `7d`, `30d`) |
| GET | /api/v1/metrics/trend | The chart series alone, for the same windows |
| GET | /api/v1/metrics/tops | Top queried domains, clients, types, response codes |
| GET | /api/v1/metrics/resolver | Cache stats and per-upstream forwarder health |
| POST | /api/v1/dns/resolve | Test active DNS resolution; reports the answer, its source and the time taken |
| POST | /api/v1/cache/flush | Drop every cached upstream answer |
| GET | /api/v1/system | Version, uptime, listeners, allowed networks and query-log storage |
| GET | /api/v1/session | Authentication status |
| GET | /metrics | Prometheus text exposition of the same telemetry |

Query-history parameters: `q` (name or client substring), `name`, `client`, `source`, `rcode` (a code, or `!CODE` for everything else — `!NOERROR` lists all errors), `type`, `since`/`until` (RFC3339), `sort` (`asc`/`desc`, default newest), `cursor` (keyset continuation id), `limit` (1–500, default 100), `count=1` (add total). Responses are `{data, next_cursor?, total?}`; an absent `next_cursor` means the end of the walk. Invalid parameters are rejected with 400.

```text
GET /api/v1/queries?rcode=NXDOMAIN&since=2026-10-22T00:00:00Z&limit=2

{"data":[
  {"id":9842,"time":"2026-10-22T09:41:03.114Z","name":"missing.example.org.",
   "type":"A","client":"192.168.1.24","source":"upstream","rcode":"NXDOMAIN",
   "duration_ms":41.2},
  …
 ],
 "next_cursor":9841,"total":37}
```

Pass `cursor=9841` on the next request (with identical filters) to continue the walk. Keyset pagination keeps deep pages as fast as the first one, and new events arriving mid-walk are never revisited.

## Batch record changes

`POST /api/v1/records/batch` backs imports and bulk edits. `create` takes new records (enabled unless stated), `update` takes full replacements identified by `id`, `delete` takes ids. The whole request is validated first and applied in one transaction, so the resolver sees all of it or none of it; a conflict or an unknown id fails the request with nothing changed. At most 5,000 operations per request.

```text
POST /api/v1/records/batch
{"create":[{"name":"wifi.office.test","type":"A","value":"10.0.7.1","ttl":300}],
 "update":[{"id":"9c0f…","name":"db.prod.internal.test","type":"A","value":"10.0.0.99","ttl":300}],
 "delete":["41ab…"]}

{"created":1,"updated":1,"deleted":1}
```

Records carry an optional `note` (up to 200 characters, for an owner or a ticket) and a server-set `updated_at`.

## Query log retention and purge

`GET /api/v1/system` reports the log under `query_log`: rows, oldest entry, size on disk, the retention in force, whether it comes from the console or from startup configuration (`retention_source`), the startup values and the accepted bounds.

A purge request names exactly one scope and answers with what it removed:

```text
POST /api/v1/queries/purge
{"older_than_days": 30, "statistics": false}

{"deleted": 412873, "statistics_cleared": false, "compacted": false, "query_log": {…}}
```

Per-minute statistics (the dashboard's charts and totals) are kept unless `statistics` is set. DNS records, settings and the resolver cache are never affected.

Management binds to loopback by default; on other interfaces, set a password or OIDC to require sign-in. All mutating endpoints require same-origin browser requests, and settings are written to SQLite before being applied.
