package observability

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// QueryFilter selects one page of persisted query history. Every field is a
// matchers value bound as a SQL parameter; nothing is interpolated.
type QueryFilter struct {
	Q      string // substring matched against the queried name or client address
	Name   string // substring matched against the queried name
	Client string // prefix matched against the client address
	Source string
	Rcode  string // exact response code, or "!CODE" for everything except it
	Type   string
	Since  time.Time
	Until  time.Time
	Cursor int64  // exclusive id bound: pages continue strictly past this row
	Sort   string // "asc" walks oldest first; anything else is newest first
	Limit  int
}

// MaxPageSize bounds the page size accepted from callers.
const MaxPageSize = 500

// exportRowCap bounds CSV exports; downloads beyond this need narrower filters.
const exportRowCap = 50_000

// order returns the SQL sort direction for keyset pagination.
func (f QueryFilter) order() string {
	if f.Sort == "asc" {
		return "ASC"
	}
	return "DESC"
}

// likePattern escapes LIKE wildcards and wraps the value for substring search.
func likePattern(value string) string {
	var b strings.Builder
	b.Grow(len(value) + 2)
	b.WriteByte('%')
	for _, r := range value {
		if r == '\\' || r == '%' || r == '_' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('%')
	return b.String()
}

func containsFold(haystack, needle string) bool {
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
}

// match applies the filter to one event; it backs the in-memory fallback and
// mirrors the SQL conditions below.
func (f QueryFilter) match(e Event) bool {
	if f.Q != "" {
		needle := strings.TrimSuffix(f.Q, ".")
		if !containsFold(e.Name, needle) && !containsFold(e.Client, needle) {
			return false
		}
	}
	if f.Name != "" && !containsFold(e.Name, strings.TrimSuffix(f.Name, ".")) {
		return false
	}
	if f.Client != "" && !strings.HasPrefix(e.Client, f.Client) {
		return false
	}
	if f.Source != "" && e.Source != f.Source {
		return false
	}
	if negated, ok := strings.CutPrefix(f.Rcode, "!"); ok {
		if e.Rcode == negated {
			return false
		}
	} else if f.Rcode != "" && e.Rcode != f.Rcode {
		return false
	}
	if f.Type != "" && e.Type != f.Type {
		return false
	}
	if !f.Since.IsZero() && e.Time.Before(f.Since) {
		return false
	}
	if !f.Until.IsZero() && !e.Time.Before(f.Until) {
		return false
	}
	return true
}

// idRange bounds a scan to the row ids logged inside a time window. Zero
// means unbounded on that side.
type idRange struct{ min, max int64 }

// windowIDs translates a time window into the row-id range that holds it.
// Rows are logged in time order, so ids grow with time: each bound is a single
// probe of the epoch index and the scan that follows walks the primary key —
// already in result order, and never touching rows outside the window. Bounds
// have one-second resolution. ok is false when the window is empty.
func (c *Collector) windowIDs(ctx context.Context, since, until time.Time) (ids idRange, ok bool, err error) {
	if !since.IsZero() {
		err = c.dbRead.QueryRowContext(ctx, "SELECT id FROM queries WHERE epoch >= ? ORDER BY epoch, id LIMIT 1", since.Unix()).Scan(&ids.min)
		if err == sql.ErrNoRows {
			return ids, false, nil
		}
		if err != nil {
			return ids, false, err
		}
	}
	if !until.IsZero() {
		err = c.dbRead.QueryRowContext(ctx, "SELECT id FROM queries WHERE epoch < ? ORDER BY epoch DESC, id DESC LIMIT 1", until.Unix()).Scan(&ids.max)
		if err == sql.ErrNoRows {
			return ids, false, nil
		}
		if err != nil {
			return ids, false, err
		}
	}
	return ids, true, nil
}

// timeOnly reports whether the filter restricts nothing but the time window.
func (f QueryFilter) timeOnly() bool {
	return f.Q == "" && f.Name == "" && f.Client == "" && f.Source == "" && f.Rcode == "" && f.Type == ""
}

// conditions builds the parameterized WHERE fragment shared by Search and
// Count, without the pagination cursor so Count totals a whole filter.
func (f QueryFilter) conditions(ids idRange) (string, []any) {
	var conds []string
	var args []any
	if ids.min > 0 {
		conds = append(conds, "id >= ?")
		args = append(args, ids.min)
	}
	if ids.max > 0 {
		conds = append(conds, "id <= ?")
		args = append(args, ids.max)
	}
	// The unary plus keeps the planner on the primary key: the id range above
	// already narrows the scan, the epoch test only trims its edges.
	if !f.Since.IsZero() {
		conds = append(conds, "+epoch >= ?")
		args = append(args, f.Since.Unix())
	}
	if !f.Until.IsZero() {
		conds = append(conds, "+epoch < ?")
		args = append(args, f.Until.Unix())
	}
	if f.Q != "" {
		pattern := likePattern(strings.TrimSuffix(f.Q, "."))
		conds = append(conds, "(name LIKE ? ESCAPE '\\' OR client LIKE ? ESCAPE '\\')")
		args = append(args, pattern, pattern)
	}
	if f.Name != "" {
		conds = append(conds, "name LIKE ? ESCAPE '\\'")
		args = append(args, likePattern(strings.TrimSuffix(f.Name, ".")))
	}
	if f.Client != "" {
		conds = append(conds, "client LIKE ? ESCAPE '\\'")
		args = append(args, likePattern(f.Client))
	}
	if f.Source != "" {
		conds = append(conds, "source = ?")
		args = append(args, f.Source)
	}
	if negated, ok := strings.CutPrefix(f.Rcode, "!"); ok {
		conds = append(conds, "rcode <> ?")
		args = append(args, negated)
	} else if f.Rcode != "" {
		conds = append(conds, "rcode = ?")
		args = append(args, f.Rcode)
	}
	if f.Type != "" {
		conds = append(conds, "type = ?")
		args = append(args, f.Type)
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// where adds the exclusive cursor bound on top of conditions().
func (f QueryFilter) where(ids idRange) (string, []any) {
	where, args := f.conditions(ids)
	if f.Cursor > 0 {
		comparison := "<"
		if f.Sort == "asc" {
			comparison = ">"
		}
		if where == "" {
			where = " WHERE id " + comparison + " ?"
		} else {
			where += " AND id " + comparison + " ?"
		}
		args = append(args, f.Cursor)
	}
	return where, args
}

// cacheKey serializes the filter for the short-lived count cache.
func (f QueryFilter) cacheKey() string {
	var b strings.Builder
	for _, part := range []string{f.Q, f.Name, f.Client, f.Source, f.Rcode, f.Type, f.Sort} {
		b.WriteString(part)
		b.WriteByte(0)
	}
	b.WriteString(f.Since.UTC().Format(time.RFC3339Nano))
	b.WriteByte(0)
	b.WriteString(f.Until.UTC().Format(time.RFC3339Nano))
	return b.String()
}

const countCacheTTL = 2 * time.Second

type countEntry struct {
	count   int64
	expires time.Time
}

// Search returns one page of query history, newest first unless Sort is
// "asc", with hasMore reporting whether another page follows.
func (c *Collector) Search(ctx context.Context, filter QueryFilter) ([]Event, bool, error) {
	if filter.Limit <= 0 || filter.Limit > MaxPageSize {
		filter.Limit = 100
	}
	if c.dbRead == nil {
		return c.searchRing(filter), false, nil
	}
	ids, ok, err := c.windowIDs(ctx, filter.Since, filter.Until)
	if err != nil || !ok {
		return []Event{}, false, err
	}
	where, args := filter.where(ids)
	rows, err := c.dbRead.QueryContext(ctx,
		"SELECT id,time,name,type,client,source,rcode,duration_ms FROM queries"+where+
			" ORDER BY id "+filter.order()+" LIMIT ?",
		append(args, filter.Limit+1)...)
	if err != nil {
		return nil, false, err
	}
	events, err := scanEvents(rows)
	if err != nil {
		return nil, false, err
	}
	hasMore := len(events) > filter.Limit
	if hasMore {
		events = events[:filter.Limit]
	}
	return events, hasMore, nil
}

// Export returns the full filtered history in chronological order for CSV
// download, hard-bounded by maxRows.
func (c *Collector) Export(ctx context.Context, filter QueryFilter, maxRows int) ([]Event, error) {
	if maxRows <= 0 || maxRows > exportRowCap {
		maxRows = exportRowCap
	}
	filter.Limit = maxRows
	filter.Cursor = 0
	if c.dbRead == nil {
		filter.Sort = "asc"
		return c.searchRing(filter), nil
	}
	ids, ok, err := c.windowIDs(ctx, filter.Since, filter.Until)
	if err != nil || !ok {
		return []Event{}, err
	}
	where, args := filter.where(ids)
	rows, err := c.dbRead.QueryContext(ctx,
		"SELECT id,time,name,type,client,source,rcode,duration_ms FROM queries"+where+
			" ORDER BY id ASC LIMIT ?", append(args, maxRows)...)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// Count totals every row matching the filter. Identical filters are served
// from a short-lived cache so paging a large history never re-scans the
// table per page just to render a total.
func (c *Collector) Count(ctx context.Context, filter QueryFilter) (int64, error) {
	key := filter.cacheKey()
	now := time.Now()
	c.countMu.Lock()
	entry, cached := c.countCache[key]
	c.countMu.Unlock()
	if cached && now.Before(entry.expires) {
		return entry.count, nil
	}
	var count int64
	if c.dbRead == nil {
		for _, e := range c.Events(c.max) {
			if filter.match(e) {
				count++
			}
		}
	} else if filter.timeOnly() && (!filter.Since.IsZero() || !filter.Until.IsZero()) {
		// A pure time window is counted from the epoch index alone.
		query, args := "SELECT COUNT(*) FROM queries WHERE epoch >= ?", []any{filter.Since.Unix()}
		if !filter.Until.IsZero() {
			query += " AND epoch < ?"
			args = append(args, filter.Until.Unix())
		}
		if err := c.dbRead.QueryRowContext(ctx, query, args...).Scan(&count); err != nil {
			return 0, err
		}
	} else {
		ids, ok, err := c.windowIDs(ctx, filter.Since, filter.Until)
		if err != nil {
			return 0, err
		}
		if ok {
			where, args := filter.conditions(ids)
			if err := c.dbRead.QueryRowContext(ctx, "SELECT COUNT(*) FROM queries"+where, args...).Scan(&count); err != nil {
				return 0, err
			}
		}
	}
	c.countMu.Lock()
	if c.countCache == nil {
		c.countCache = make(map[string]countEntry)
	}
	if len(c.countCache) >= 64 {
		c.countCache = make(map[string]countEntry)
	}
	c.countCache[key] = countEntry{count: count, expires: now.Add(countCacheTTL)}
	c.countMu.Unlock()
	return count, nil
}

// TopEntry is one ranked aggregation row.
type TopEntry struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// ProblemEntry is one name that kept failing to resolve, with the response
// code it failed with.
type ProblemEntry struct {
	Name  string `json:"name"`
	Rcode string `json:"rcode"`
	Count int64  `json:"count"`
}

// Tops ranks the most queried names, busiest clients, the most common record
// types and response codes, and the names that fail most, inside a window.
type Tops struct {
	Domains  []TopEntry     `json:"domains"`
	Clients  []TopEntry     `json:"clients"`
	Types    []TopEntry     `json:"types"`
	Rcodes   []TopEntry     `json:"rcodes"`
	Problems []ProblemEntry `json:"problems"`
	// Queries is how many log rows the rankings were computed from;
	// UniqueDomains and UniqueClients count distinct values among them.
	Queries       int64 `json:"queries"`
	UniqueDomains int   `json:"unique_domains"`
	UniqueClients int   `json:"unique_clients"`
	// CoveredSince is the time of the oldest log row included. It is later
	// than the requested window start when retention or the scan budget cut
	// the window short.
	CoveredSince *time.Time `json:"covered_since,omitempty"`
}

// scanBudget caps how many of the newest log rows one ranking pass reads, so
// a month-long window over a multi-million-row log stays interactive.
const scanBudget = 2_000_000

// rankingTTL scales a ranking's cache lifetime with the width of its window.
func rankingTTL(span time.Duration) time.Duration {
	return min(max(span/120, 30*time.Second), 5*time.Minute)
}

// rankingTimeout bounds one background ranking pass.
const rankingTimeout = time.Minute

// Tops returns top-N aggregations for queries logged since the given time,
// computed with a single bounded scan folded in Go.
func (c *Collector) Tops(ctx context.Context, since time.Time, limit int) (Tops, error) {
	if limit <= 0 {
		limit = 10
	}
	if c.dbRead == nil {
		return capTops(c.topsRing(since, max(limit, 50)), limit), nil
	}
	tops, err := c.computeTops(ctx, since)
	if err != nil {
		return Tops{}, err
	}
	return capTops(tops, limit), nil
}

// WindowTops serves Tops for a named trend window through the ranking cache,
// which is what dashboards and scrapers should call.
func (c *Collector) WindowTops(window string, limit int) (Tops, error) {
	span, ok := TrendSpan(window)
	if !ok {
		return Tops{}, fmt.Errorf("unknown trend window %q", window)
	}
	if limit <= 0 {
		limit = 10
	}
	if c.dbRead == nil {
		return c.Tops(context.Background(), time.Now().Add(-span), limit)
	}
	tops, err := c.topsCache.get(window, rankingTTL(span), func() (Tops, error) {
		ctx, cancel := context.WithTimeout(context.Background(), rankingTimeout)
		defer cancel()
		return c.computeTops(ctx, time.Now().Add(-span))
	})
	if err != nil {
		return Tops{}, err
	}
	return capTops(tops, limit), nil
}

// capTops trims cached results down to a smaller requested limit.
func capTops(tops Tops, limit int) Tops {
	tops.Domains = tops.Domains[:min(len(tops.Domains), limit)]
	tops.Clients = tops.Clients[:min(len(tops.Clients), limit)]
	tops.Types = tops.Types[:min(len(tops.Types), limit)]
	tops.Rcodes = tops.Rcodes[:min(len(tops.Rcodes), limit)]
	tops.Problems = tops.Problems[:min(len(tops.Problems), limit)]
	return tops
}

// scanStart returns the first row id a ranking over [since, now) reads, and
// the logged time of that row.
func (c *Collector) scanStart(ctx context.Context, since time.Time) (first int64, covered *time.Time, err error) {
	ids, ok, err := c.windowIDs(ctx, since, time.Time{})
	if err != nil || !ok {
		return 0, nil, err
	}
	var newest int64
	if err = c.dbRead.QueryRowContext(ctx, "SELECT MAX(id) FROM queries").Scan(&newest); err != nil {
		return 0, nil, err
	}
	first = max(ids.min, newest-scanBudget+1)
	var epoch int64
	if err = c.dbRead.QueryRowContext(ctx, "SELECT epoch FROM queries WHERE id >= ? ORDER BY id LIMIT 1", first).Scan(&epoch); err != nil {
		return 0, nil, err
	}
	at := time.Unix(epoch, 0).UTC()
	return first, &at, nil
}

// tally accumulates the counters behind a Tops result.
type tally struct {
	domains, clients, types, rcodes map[string]int64
	problems                        map[[2]string]int64
	queries                         int64
}

func newTally() *tally {
	return &tally{
		domains: make(map[string]int64), clients: make(map[string]int64),
		types: make(map[string]int64), rcodes: make(map[string]int64),
		problems: make(map[[2]string]int64),
	}
}

func (t *tally) add(name, client, recordType, rcode string) {
	t.queries++
	t.domains[name]++
	t.clients[client]++
	t.types[recordType]++
	t.rcodes[rcode]++
	if rcode != "NOERROR" {
		t.problems[[2]string{name, rcode}]++
	}
}

func (t *tally) tops(limit int) Tops {
	// Raw client strings may still carry a source port in old rows; fold them
	// per host once per distinct value rather than once per row.
	hosts := make(map[string]int64, len(t.clients))
	for client, count := range t.clients {
		hosts[normalizeClient(client)] += count
	}
	problems := make([]ProblemEntry, 0, len(t.problems))
	for key, count := range t.problems {
		problems = append(problems, ProblemEntry{Name: key[0], Rcode: key[1], Count: count})
	}
	slices.SortFunc(problems, func(a, b ProblemEntry) int {
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Rcode, b.Rcode))
	})
	return Tops{
		Domains:       topOf(t.domains, limit),
		Clients:       topOf(hosts, limit),
		Types:         topOf(t.types, limit),
		Rcodes:        topOf(t.rcodes, limit),
		Problems:      problems[:min(len(problems), limit)],
		Queries:       t.queries,
		UniqueDomains: len(t.domains),
		UniqueClients: len(hosts),
	}
}

func (c *Collector) computeTops(ctx context.Context, since time.Time) (Tops, error) {
	first, covered, err := c.scanStart(ctx, since)
	if err != nil {
		return Tops{}, err
	}
	counts := newTally()
	if covered != nil {
		rows, err := c.dbRead.QueryContext(ctx, "SELECT name, client, type, rcode FROM queries WHERE id >= ?", first)
		if err != nil {
			return Tops{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var name, client, recordType, rcode string
			if err := rows.Scan(&name, &client, &recordType, &rcode); err != nil {
				return Tops{}, err
			}
			counts.add(name, client, recordType, rcode)
		}
		if err := rows.Err(); err != nil {
			return Tops{}, err
		}
	}
	tops := counts.tops(50)
	tops.CoveredSince = covered
	return tops, nil
}

// NameUsage is how often, and how recently, a name was answered locally.
type NameUsage struct {
	Count    int64     `json:"count"`
	LastSeen time.Time `json:"last_seen"`
}

// Usage reports per-name local answer counts for the records page.
type Usage struct {
	Names        map[string]NameUsage `json:"names"`
	CoveredSince *time.Time           `json:"covered_since,omitempty"`
}

// LocalUsage counts, per queried name, the answers served from local records
// since the given time. It reads the query log rather than instrumenting the
// resolver, so the DNS hot path pays nothing for it.
func (c *Collector) LocalUsage(ctx context.Context, since time.Time) (Usage, error) {
	usage := Usage{Names: make(map[string]NameUsage)}
	if c.dbRead == nil {
		for _, e := range c.Events(c.max) {
			if e.Source != "local" || e.Time.Before(since) {
				continue
			}
			entry := usage.Names[e.Name]
			entry.Count++
			if e.Time.After(entry.LastSeen) {
				entry.LastSeen = e.Time
			}
			usage.Names[e.Name] = entry
		}
		return usage, nil
	}
	first, covered, err := c.scanStart(ctx, since)
	if err != nil || covered == nil {
		return usage, err
	}
	usage.CoveredSince = covered
	rows, err := c.dbRead.QueryContext(ctx,
		"SELECT name, COUNT(*), MAX(epoch) FROM queries WHERE id >= ? AND source = 'local' GROUP BY name", first)
	if err != nil {
		return Usage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var count, last int64
		if err := rows.Scan(&name, &count, &last); err != nil {
			return Usage{}, err
		}
		key := strings.ToLower(name)
		entry := usage.Names[key]
		entry.Count += count
		if at := time.Unix(last, 0).UTC(); at.After(entry.LastSeen) {
			entry.LastSeen = at
		}
		usage.Names[key] = entry
	}
	return usage, rows.Err()
}

// WindowUsage serves LocalUsage for a named trend window through the ranking
// cache.
func (c *Collector) WindowUsage(window string) (Usage, error) {
	span, ok := TrendSpan(window)
	if !ok {
		return Usage{}, fmt.Errorf("unknown trend window %q", window)
	}
	if c.dbRead == nil {
		return c.LocalUsage(context.Background(), time.Now().Add(-span))
	}
	return c.usageCache.get(window, rankingTTL(span), func() (Usage, error) {
		ctx, cancel := context.WithTimeout(context.Background(), rankingTimeout)
		defer cancel()
		return c.LocalUsage(ctx, time.Now().Add(-span))
	})
}

func scanEvents(rows *sql.Rows) ([]Event, error) {
	defer rows.Close()
	out := make([]Event, 0, 100)
	for rows.Next() {
		var e Event
		var ts string
		if err := rows.Scan(&e.ID, &ts, &e.Name, &e.Type, &e.Client, &e.Source, &e.Rcode, &e.DurationMS); err != nil {
			return nil, err
		}
		parsed, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return nil, err
		}
		e.Time = parsed
		out = append(out, e)
	}
	return out, rows.Err()
}

// searchRing applies the filter over the in-memory ring when no history
// database is open, emulating the keyset ordering of the SQLite path.
func (c *Collector) searchRing(filter QueryFilter) []Event {
	events := c.Events(c.max)
	matched := make([]Event, 0, len(events))
	for _, e := range events {
		if filter.match(e) {
			matched = append(matched, e)
		}
	}
	if filter.Sort == "asc" {
		slices.Reverse(matched)
	}
	if filter.Cursor > 0 {
		start := 0
		for start < len(matched) {
			if filter.Sort == "asc" {
				if matched[start].ID > filter.Cursor {
					break
				}
			} else if matched[start].ID < filter.Cursor {
				break
			}
			start++
		}
		matched = matched[start:]
	}
	limit := filter.Limit
	if limit <= 0 || limit > MaxPageSize {
		limit = 100
	}
	return matched[:min(len(matched), limit)]
}

func (c *Collector) topsRing(since time.Time, limit int) Tops {
	counts := newTally()
	for _, e := range c.Events(c.max) {
		if e.Time.Before(since) {
			continue
		}
		counts.add(e.Name, e.Client, e.Type, e.Rcode)
	}
	return counts.tops(limit)
}

// normalizeClient reduces a recorded client endpoint to its host address so
// aggregation groups by machine rather than by ephemeral source port. Events
// recorded before the resolver stored bare IPs keep their ip:port form in
// history, so both shapes must fold into the same key.
func normalizeClient(client string) string {
	if ap, err := netip.ParseAddrPort(client); err == nil {
		return ap.Addr().String()
	}
	if host, _, err := net.SplitHostPort(client); err == nil && host != "" {
		return host
	}
	return client
}

// topOf ranks counts by descending volume with the value as a stable tiebreak.
func topOf(counts map[string]int64, limit int) []TopEntry {
	entries := make([]TopEntry, 0, len(counts))
	for value, count := range counts {
		entries = append(entries, TopEntry{Value: value, Count: count})
	}
	slices.SortFunc(entries, func(a, b TopEntry) int {
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return strings.Compare(a.Value, b.Value)
	})
	return entries[:min(len(entries), limit)]
}
