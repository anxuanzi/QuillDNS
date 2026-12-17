# QuillDNS architecture

QuillDNS is a Go-native DNS override proxy with an embedded Vue 3 control plane, a dedicated API, and first-party observability. It requires no Redis, PostgreSQL, Prometheus, Grafana or separate Node server at runtime.

## Topology

```mermaid
flowchart TD
  DNS[DNS Clients UDP/TCP] --> ACL[CIDR Access Policy]
  ACL --> RES[Go DNS Resolver]
  RES --> LOCAL[Immutable Local RRsets]
  RES --> CACHE[Bounded TTL Response Cache]
  RES --> UP[Public Upstreams]
  ADMIN[Browser - Vue SPA] --> AUTH[Optional OIDC Session]
  AUTH --> API[Go HTTP API]
  API --> REC[(SQLite Records)]
  API --> CFG[(SQLite Resolver Settings)]
  REC -- snapshot publication --> LOCAL
  CFG -- atomic publication --> UP
  RES --> TELEMETRY[Built-in Query Events]
  TELEMETRY --> LOGDB[(SQLite Query History)]
  API --> LOGDB
```

## Bounded contexts

| Context | Package | Responsibility |
|---|---|---|
| Record management | `internal/records` | Canonicalization, record invariants, SQLite transactions, immutable snapshots |
| Resolution | `internal/dnsserver` | UDP/TCP DNS, local-first lookup, positive caching, upstream fallback and client policy |
| Resolver settings | `internal/settings` | Validated ordered upstreams, durable settings |
| Observability | `internal/observability` | Bounded in-memory counters, asynchronous SQLite query history with retention, analytics and Prometheus exposition |
| Management API | `internal/httpapi` | Versioned request/response protocol, orchestration |
| Authentication | `internal/auth` | OIDC Code + PKCE, ID token validation and short-lived browser sessions |
| Frontend | `web/src/features` | View-specific Vue components, Pinia Colada server state and Nuxt UI |
| Embedded UI | `webassets` | Static file embedding into the Go executable with `go:embed` |

## DNS query contract

1. Validate client CIDR and DNS question. Reject unauthorized clients with REFUSED.
2. Look up the fully qualified name in the local records. If the name holds any enabled record, answer locally: the RRset of the queried type, the name's CNAME (an alias override, which conflicts with other types at the same name), or NOERROR with an empty answer (NODATA) and a synthetic SOA when the name has neither.
3. If the name is not local, consult the bounded positive cache, unless EDNS or DNSSEC-sensitive options require bypass.
4. Forward to upstream resolvers in order, retrying truncated UDP replies over TCP.
5. Emit bounded in-memory telemetry and asynchronous history with no SQL writes on the DNS hot path.

**Split-horizon override semantics:** a local record makes its *name* local, as Unbound's default `transparent` local zones and CoreDNS's `hosts` plugin do. A local A record for `db.internal.example` means a TXT or AAAA query for that same name gets NODATA from QuillDNS and is never forwarded. Forwarding it would leak the private name, and the public answer, NXDOMAIN, would claim the name does not exist. Clients such as musl's `getaddrinfo` then fail the whole lookup. To override one type of a public name, define every type clients need at that name. Names *below* a local name (`x.db.internal.example`) are not local and still forward; QuillDNS is not an authoritative server for zones.

The NODATA answer carries an SOA owned by the queried name, with server names under the reserved `.invalid` TLD. Its TTL and MINIMUM are the shortest TTL at the name, capped at 60 seconds, so clients negative-cache it per RFC 2308 and see a newly added type soon.

## Management lifecycle

Record writes validate the full prospective set, persist through embedded SQLite, and publish an immutable snapshot. Queries never access SQLite. Upstream settings similarly persist and publish atomically to the resolver; the existing public response cache is invalidated on upstream change. The Vue SPA uses API endpoints rather than directly accessing any database or server internals.

## Authentication and private-network defaults

Management and the DNS listener default to loopback, with loopback client CIDRs. Management may bind to any interface; set `QUILLDNS_PASSWORD`, or configure OIDC behind an HTTPS reverse proxy, to require sign-in. Explicitly allow trusted client CIDRs when serving a private subnet. Never expose unrestricted recursive DNS to the internet.

## Current limitations / release blockers

- DNS cache is deliberately conservative and currently caches positive responses only; test full RFC and DNSSEC semantics.
- Upstreams support UDP/TCP, not yet DNS-over-HTTPS/TLS/QUIC. Consecutive-failure breaking (three failures → 30-second cooldown) is implemented, but full active health scoring is not.
- TXT/MX/SRV and other common local records are supported, but wildcard records, HTTPS/SVCB/CAA and complete zone-authoritative behavior are not complete.
- Client access restrictions exist, but sustained-abuse rate limiting and realistic load testing are pending.
- OIDC is implemented but needs identity-provider integration tests, refresh/session lifecycle review, and security audit before broad exposure.
- Query history persists with bounded event queues, retention that is configurable at startup and from the console (time and row limit), purge on demand, server-side keyset pagination, filtering, rankings, and an optional Prometheus endpoint; privacy controls for query-name logging are outstanding.
- Cross-platform AMD64/ARM64 images and browser-based end-to-end tests run in CI; stable versioned release artifacts and reproducible release builds remain outstanding.
- Automated race-enabled tests and builds are necessary, but do not constitute proof of production readiness.

See [testing](testing.md), [security](../SECURITY.md), and [deployment](../deploy/README.md).
