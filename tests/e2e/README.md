# Browser acceptance tests

Playwright runs headless Chromium against the **built and embedded Vue 3 SPA** from the Go binary, using an isolated SQLite database. Tests exercise the dashboard, record grouping, creation, bulk edit and import through the UI, lookup verification, query-log filters, settings and a mobile viewport, and check that every view is restorable from its URL.

## Run locally

```sh
cd web && bun install --frozen-lockfile && bun run build && cd ..
go build -o quilldns ./cmd/quilldns
./quilldns -dns 127.0.0.1:11053 -http 127.0.0.1:18080 -data /tmp/quilldns-e2e.sqlite
```

In another terminal:

```sh
python -m pip install playwright==1.56.0
python -m playwright install chromium
python tests/e2e/test_console.py
```

**Only run against a disposable database**: tests create DNS records. CI uploads actual browser screenshots as `quilldns-ui-screenshots`. These are not promotional mockups and do not contain production user data.

When modifying the UI, review both the automated assertions and the resulting 1440px/390px screenshots for clipping, hierarchy, contrast, focus states and responsive layout.

## UI quality checks

The test sends real UDP DNS queries into the resolver, waits for the per-minute statistics to persist, and then checks what an operator would notice:

- every page answers on its own URL (the server must not redirect deep links), and filters, grouping, time range and open dialogs survive a reload;
- charts render inside their cards on desktop and mobile, and the crosshair tooltip lists every series;
- no page overflows horizontally at 390px;
- every select keeps its width whatever is chosen, and its menu shows each option in full and closes on Escape;
- buttons, switches and menu items show a pointer cursor; save buttons do not spin at rest and recover after a rejected save;
- the browser reports no uncaught errors or console errors, and requests nothing outside the QuillDNS origin (icons and fonts are bundled).

Set `QUILLDNS_E2E_CHROMIUM=/path/to/chrome` to use a specific browser binary.
