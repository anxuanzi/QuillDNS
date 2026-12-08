# Overview UI

The dashboard for one time range (`?range=1h|6h|24h|7d|30d`): headline numbers with their change against the previous period, traffic by answer source, latency percentiles, errors, the busiest names and clients, failing lookups, and upstream and cache health.

Totals and charts come from `GET /api/v1/metrics/overview`, which reads per-minute statistics and so stays fast and complete however large the query log is. Rankings come from `GET /api/v1/metrics/tops`, which reads the bounded raw log; when the log covers less than the selected range the page says so. Every ranked row links to the query log with the matching filter and range. The UI never requires Prometheus or Grafana.
