# Operator settings

Settings an administrator changes from the console, persisted in SQLite so they survive restarts. They live in the same file as records, in their own table and Go bounded context. No external daemon is required.

## Upstream resolvers

The ordered list of public DNS resolvers. Only numeric IP:port addresses are accepted; duplicate or empty configurations are rejected. On a successful update, the management layer persists the configuration first and publishes a new immutable snapshot to the DNS engine, invalidating the old response cache. DNS queries read snapshots only, never SQLite. DoH/DoT remain future work.

## Query log retention

How many days of logged queries are kept and the row limit behind it (`LogRetention`), validated against the same bounds as the startup configuration. Nothing is stored until an administrator saves a retention; from then on the saved one takes precedence over `QUILLDNS_LOG_RETENTION_DAYS` and `QUILLDNS_LOG_MAX_ROWS`, including across restarts, until it is cleared again. A saved value that is no longer valid is ignored in favour of the startup configuration rather than stopping the process.
