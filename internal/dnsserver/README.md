# DNS resolution domain

The Go DNS server uses `miekg/dns` for UDP/TCP and an in-memory RRset index. Resolution: local name (exact RRset, CNAME, or NODATA) → bounded response cache → ordered public DNS upstreams. The query handler never uses SQL or filesystem I/O.

## Access restrictions
All DNS clients are denied unless their IP address is in `--allow-networks`. Defaults are `127.0.0.0/8,::1/128`. Change both the DNS bind address and the CIDRs for private infrastructure use. Do not allow `0.0.0.0/0` or `::/0` on a publicly reachable endpoint.

## DNS behavior and remaining limitations
- Incoming UDP and TCP supported; truncated upstream UDP queries retry with TCP.
- Only plain UDP/TCP upstreams are available. Health-aware upstream scoring, DoT, DoH and DoQ remain future work.
- A name that holds any enabled local record is answered locally for every type. A type the name lacks gets NOERROR with an empty answer (NODATA) and a synthetic SOA, so clients negative-cache it; the question is never forwarded. Names below a local name still forward.
- Locally synthetic answers are not marked DNSSEC authenticated.
- The response cache is bounded and TTL-aware, capped at 5 minutes. Queries with plain EDNS(0) — what most stub resolvers send — are cached; the OPT record is rebuilt per client. Requests that ask for DNSSEC records (DO), set CD or AD, or carry EDNS options such as client subnet bypass the cache.
- Negative answers (NXDOMAIN and empty NOERROR) are cached per RFC 2308 when the upstream includes an SOA, for the SOA's negative TTL capped at 60 seconds. This keeps repeated lookups of public names that lack a type, such as AAAA for an IPv4-only site, from going upstream every time.
- UDP responses larger than the client's advertised size (512 bytes without EDNS) are truncated with TC set, so the client retries over TCP.
- `POST /api/v1/cache/flush` empties the cache.
- Wildcards, DNSSEC policy, detailed CNAME resolution, retry classification and additional RFC edge cases need further integration tests.
