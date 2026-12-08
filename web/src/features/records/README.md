# DNS record management UI

Lists, filters, creates, edits, imports and exports local records. The Go records bounded context remains authoritative for validation and conflict prevention; the form's own checks only save a round trip.

- **Grouping** (`?group=`): `zone` lays records out as a tree of zones and sub-domains (a sub-domain becomes a collapsible group once two names live under it; a lone branch is folded into its row), `target` groups records that share a target (an address or a hostname) so they can be retargeted together, and lists the rest after them, `flat` is one sortable list. Names sort by hierarchy, not spelling, so siblings stay adjacent. The logic is in `src/lib/dns.ts`.
- **Usage**: each row shows how often its name was answered locally in the chosen window (`GET /api/v1/records/usage`), and "unused" is a filter.
- **Bulk edits** (enable, disable, TTL, retarget, delete) and **import** go through `POST /api/v1/records/batch`, which applies everything or nothing.
- **Import** accepts hosts-file lines, zone-file lines, `name TYPE value` and the JSON export, and previews what will be created before writing.
- The editor is addressable: `/records?new=1&name=db.internal` and `/records?edit=<id>`.

All eight types are supported: A, AAAA, CNAME, TXT, MX, SRV, PTR and CAA. Wildcard records are not supported by the resolver yet.
