# Records bounded context

Validated, immutable, type-specific local DNS record snapshots. Read requests avoid locks and database access; writes persist transactionally to an embedded SQLite database in WAL mode, then atomically publish a new in-memory snapshot. Domains own DNS semantics; neither HTTP nor the UI implements record invariants.

## Supported types
A, AAAA, CNAME, TXT, MX, SRV, PTR and CAA. The same name may have multiple distinct RRsets; a CNAME cannot coexist with other record types at the same enabled owner. TXT values are encoded into DNS character strings. A record may carry a `note` (up to 200 characters on one line) and records the time it was last saved.

`Store.Apply` validates a set of upserts and deletes together, writes them in one transaction and publishes one new snapshot, so a bulk edit or an import is all-or-nothing and resolvers never see half of it.

A local record makes its *name* local. `Store.Answer` reports the RRset of the queried type, the name's CNAME, or, when the name holds neither, that the name exists with no data (NODATA), together with the shortest TTL at the name. Unknown names, names that hold only disabled records, and names below a local name are not local. `ANY` returns every local RRset at the name, ordered by type. Wildcards and full authoritative DNS zones require dedicated semantics and are not supported in this release.

## Storage
The `--data` parameter is an SQLite database path, by default `./data/quilldns.db`. Do not point it at the obsolete pre-SQLite JSON file. Run backup commands using SQLite's backup API or stop the service before copying the database with its WAL files.
