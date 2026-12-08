# Settings

One section per address (`/settings/upstreams`, `/cache`, `/access`, `/storage`, `/about`).

- **Upstream resolvers**: ordered list with live health per resolver. Saving validates, persists to SQLite and hot-applies to the resolver without a restart.
- **Resolver cache**: occupancy and hit rate, and a flush (`POST /api/v1/cache/flush`).
- **Query log storage**: how large the log is and how far back it reaches; the retention (days kept and row limit), editable here and applied without a restart (`PUT /api/v1/queries/retention`); and clearing the log on demand, everything or only what is older than a chosen age (`POST /api/v1/queries/purge`). A retention saved here overrides the startup configuration until "Use startup configuration" resets it.
- **Access**, **About**: read-only views of how the server was started (`GET /api/v1/system`) — sign-in mode, listeners, allowed client networks, version.

OIDC is configured using server environment variables, never stored in browser local storage. When OIDC is disabled, the management service remains loopback-only.
