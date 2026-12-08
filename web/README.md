# Web management application

Vue 3 + TypeScript SPA compiled by Vite and styled with Nuxt UI v4. Pinia Colada manages server-state queries and invalidation. No React or Nuxt runtime. Everything — code, icons, fonts — is compiled into the bundle and embedded in the Go binary, so the console works on networks without internet access and never calls a third party.

## Development
1. `bun install --frozen-lockfile`
2. `bun run dev` (Vite dev server at localhost:5173 with API proxy to localhost:8080)
3. Run the Go server independently: `go run ./cmd/quilldns`.
4. `bun run build` writes `../webassets/dist`, which `go:embed` includes in the final binary.

The committed `webassets/dist/index.html` is a deliberate development placeholder. A release must build the frontend before compiling Go.

## Pages and URLs

Every page has its own path, and every filter lives in the query string. Reloading, bookmarking or pasting a link restores exactly what was on screen.

| Path | Page | State kept in the URL |
|:--|:--|:--|
| `/` | Overview dashboard | `range` |
| `/records` | DNS records | `q`, `type`, `status`, `group`, `sort`, `dir`, `usage`, plus `new=1`, `edit=<id>`, `import=1` to open a dialog |
| `/queries` | Query log | `q`, `name`, `client`, `type`, `source`, `rcode`, `range` or `from`/`to`, `sort`, `cursor`, `limit` |
| `/lookup` | Test a lookup | `name`, `type` (opening the link runs the lookup) |
| `/settings/:section` | Settings | the section: `upstreams`, `cache`, `access`, `storage`, `about` |

`src/lib/query-state.ts` provides the refs that read and write these parameters. The Go server answers any non-file path with the app shell (`webassets/assets.go`), so deep links work on a cold load.

## Layout of the source

- `src/App.vue` — the shell: sidebar with live resolver health, top bar, command palette (`Ctrl/⌘ K`), shared auto-refresh control, theme toggle.
- `src/router.ts` — the route table.
- `src/features/*` — one directory per page. Never keep a second authoritative copy of server data; queries belong to Pinia Colada.
- `src/components` — shared pieces: `TimeChart`, `Sparkline`, `StatCard`, `BarList`, `SegmentBar`, `RangePicker`, badges.
- `src/lib` — the typed API client, DNS name helpers (zone grouping, import/export formats), formatting, URL state, live refresh.
- `src/style.css` — the design tokens. Pages use the `--qd-*` roles; Nuxt UI's `--ui-*` variables are mapped onto the same roles, so library controls and hand-written markup always agree. Light and dark are two sets of values for the same tokens.

## Charts

Charts are small hand-written SVG components (`src/components/TimeChart.vue`), not a chart library: stacked areas, lines and stacked columns over a shared time axis, with a legend that toggles series and a crosshair tooltip that reads every series at the hovered moment. Series colours are fixed per meaning (`--qd-local`, `--qd-cache`, `--qd-upstream`, the latency ramp) and were checked for colour-vision separation in both themes; status colours are reserved for state and always accompany an icon or label.

The dashboard plots only what the API measured. The newest bucket is still filling, so traffic is drawn as a rate over the time actually elapsed instead of diving toward zero; buckets with no queries leave a gap in latency lines rather than an invented value.

## Motion

Page changes, list reordering, bar widths and headline numbers animate briefly (150–450 ms) to show what changed. All motion is disabled under `prefers-reduced-motion`.
