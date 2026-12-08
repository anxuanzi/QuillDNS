# Settings

One section per address (`/settings/upstreams`, `/cache`, `/access`, `/storage`, `/about`).

- **Upstream resolvers**: ordered list with live health per resolver. Saving validates, persists to SQLite and hot-applies to the resolver without a restart.
- **Resolver cache**: occupancy and hit rate, and a flush (`POST /api/v1/cache/flush`).
- **Access**, **Query log storage**, **About**: read-only views of how the server was started (`GET /api/v1/system`) — sign-in mode, listeners, allowed client networks, log row budget and how far back the log actually reaches.

OIDC is configured using server environment variables, never stored in browser local storage. When OIDC is disabled, the management service remains loopback-only.
