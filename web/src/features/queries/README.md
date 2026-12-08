# Query history view

Searches the SQLite-backed query log server-side. Every filter (text search, name, client, type, answer source, response code, time range, sort order and page cursor) is in the URL, so a filtered view can be shared. Clicking a name or client filters by it; the row menu jumps to a lookup or to creating a local record for that name.

The first page follows the shared auto-refresh interval and highlights rows that arrived since the last refresh; paging pauses it. The total is counted when filters change, not on every refresh. Query rows contain client addresses and hostnames, so the management API must remain protected.
