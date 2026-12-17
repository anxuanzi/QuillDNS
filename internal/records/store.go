package records

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/miekg/dns"
	_ "modernc.org/sqlite"
)

// Snapshot is immutable once published. Readers never acquire the writer lock.
type Snapshot struct {
	Items []Record
	Index map[string]map[uint16][]Record
}
type Store struct {
	mu       sync.Mutex
	db       *sql.DB
	snapshot atomic.Pointer[Snapshot]
}

var ErrNotFound = errors.New("record not found")
var ErrConflict = errors.New("record conflicts with an existing record")

// Open initializes the embedded, transactional SQLite record store.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, statement := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA synchronous=NORMAL",
		"CREATE TABLE IF NOT EXISTS dns_records(id TEXT PRIMARY KEY, payload TEXT NOT NULL)",
	} {
		if _, err = db.Exec(statement); err != nil {
			db.Close()
			return nil, fmt.Errorf("initialize records: %w", err)
		}
	}
	rows, err := db.Query("SELECT payload FROM dns_records ORDER BY id")
	if err != nil {
		db.Close()
		return nil, err
	}
	items := make([]Record, 0)
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			break
		}
		var record Record
		if err = json.Unmarshal([]byte(raw), &record); err != nil {
			break
		}
		items = append(items, record)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("load records: %w", err)
	}
	snap, err := build(items)
	if err != nil {
		db.Close()
		return nil, err
	}
	store := &Store{db: db}
	store.snapshot.Store(snap)
	return store, nil
}
func (s *Store) Close() error { return s.db.Close() }

func build(items []Record) (*Snapshot, error) {
	snap := &Snapshot{Items: make([]Record, 0, len(items)), Index: make(map[string]map[uint16][]Record)}
	ids := make(map[string]bool)
	owners := make(map[string]map[string]bool)
	unique := make(map[string]bool)
	for _, original := range items {
		r := original
		if err := r.Validate(); err != nil {
			return nil, fmt.Errorf("record %q: %w", r.ID, err)
		}
		if r.ID == "" || ids[r.ID] {
			return nil, errors.New("duplicate or empty record id")
		}
		ids[r.ID] = true
		snap.Items = append(snap.Items, r)
		if !r.Enabled {
			continue
		}
		identity := fmt.Sprintf("%s|%s|%s|%d|%d|%d", r.Name, r.Type, r.Value, r.Priority, r.Weight, r.Port)
		if unique[identity] {
			return nil, fmt.Errorf("%w: %s %s %s is defined twice", ErrConflict, r.Name, r.Type, r.Value)
		}
		unique[identity] = true
		types := owners[r.Name]
		if types == nil {
			types = map[string]bool{}
			owners[r.Name] = types
		}
		types[r.Type] = true
		if snap.Index[r.Name] == nil {
			snap.Index[r.Name] = make(map[uint16][]Record)
		}
		qt := dns.StringToType[r.Type]
		snap.Index[r.Name][qt] = append(snap.Index[r.Name][qt], r)
	}
	for name, types := range owners {
		if types["CNAME"] && len(types) > 1 {
			return nil, fmt.Errorf("%w: %s has a CNAME and cannot hold other record types", ErrConflict, name)
		}
	}
	sort.Slice(snap.Items, func(i, j int) bool {
		if snap.Items[i].Name != snap.Items[j].Name {
			return snap.Items[i].Name < snap.Items[j].Name
		}
		return snap.Items[i].ID < snap.Items[j].ID
	})
	return snap, nil
}

// List returns a copy of every record. It is never nil, so an empty store
// is served as an empty JSON list rather than null.
func (s *Store) List() []Record { return append([]Record{}, s.snapshot.Load().Items...) }

// Answer is the local store's reply to one question.
type Answer struct {
	// Records is the RRset of the queried type, or the CNAME at the name,
	// which answers every type.
	Records []dns.RR
	// Exists reports that the name holds at least one enabled record. Exists
	// with no Records is NODATA: the name is local but has no RRset of the
	// queried type, and the question must not be forwarded.
	Exists bool
	// MinTTL is the lowest TTL among the records at the name. It is set only
	// for NODATA, where it bounds how long the empty answer may be cached.
	MinTTL uint32
}

// Answer looks up one question in a single snapshot. A name is local when it
// holds any enabled record; names below it are not.
func (s *Store) Answer(name string, kind uint16) Answer {
	types, exists := s.snapshot.Load().Index[strings.ToLower(dns.Fqdn(name))]
	if !exists {
		return Answer{}
	}
	var rrsets []Record
	switch {
	case kind == dns.TypeANY:
		rrsets = allRRsets(types)
	case len(types[kind]) > 0:
		rrsets = types[kind]
	case kind != dns.TypeCNAME:
		rrsets = types[dns.TypeCNAME]
	}
	if len(rrsets) == 0 {
		answer := Answer{Exists: true, MinTTL: ^uint32(0)}
		for _, rrset := range types {
			for _, r := range rrset {
				answer.MinTTL = min(answer.MinTTL, r.TTL)
			}
		}
		return answer
	}
	ans := make([]dns.RR, 0, len(rrsets))
	for _, r := range rrsets {
		rr, _ := r.RR()
		ans = append(ans, rr)
	}
	return Answer{Records: ans, Exists: true}
}

// allRRsets flattens every RRset at a name, ordered by type, for ANY.
func allRRsets(types map[uint16][]Record) []Record {
	kinds := make([]uint16, 0, len(types))
	for kind := range types {
		kinds = append(kinds, kind)
	}
	sort.Slice(kinds, func(i, j int) bool { return kinds[i] < kinds[j] })
	var out []Record
	for _, kind := range kinds {
		out = append(out, types[kind]...)
	}
	return out
}

// Lookup returns the local RRset (or CNAME) for a name and type, and whether
// there is one. It does not distinguish an unknown name from NODATA; the
// resolver uses Answer for that.
func (s *Store) Lookup(name string, kind uint16) ([]dns.RR, bool) {
	answer := s.Answer(name, kind)
	return answer.Records, len(answer.Records) > 0
}

// Save creates the record, or replaces the stored record with the same ID.
func (s *Store) Save(record Record) error {
	return s.Apply([]Record{record}, nil)
}

// Delete removes one record by ID.
func (s *Store) Delete(id string) error {
	return s.Apply(nil, []string{id})
}

// Apply deletes and then upserts a set of records as one atomic change: the
// result is validated as a whole, written in a single transaction and
// published as a single snapshot, so resolvers never observe a half-applied
// import or bulk edit. Any invalid record, conflict or unknown delete ID
// rejects the entire change.
func (s *Store) Apply(upserts []Record, deletes []string) error {
	upserts = append([]Record(nil), upserts...)
	for i := range upserts {
		if err := upserts[i].Validate(); err != nil {
			if len(upserts) > 1 {
				// In a batch the caller needs to know which entry is at fault.
				return fmt.Errorf("%s: %w", strings.TrimSpace(upserts[i].Name), err)
			}
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.snapshot.Load().Items
	removed := make(map[string]bool, len(deletes))
	for _, id := range deletes {
		removed[id] = true
	}
	position := make(map[string]int, len(old)+len(upserts))
	items := make([]Record, 0, len(old)+len(upserts))
	for _, r := range old {
		if removed[r.ID] {
			delete(removed, r.ID)
			continue
		}
		position[r.ID] = len(items)
		items = append(items, r)
	}
	if len(removed) > 0 {
		return ErrNotFound
	}
	for _, r := range upserts {
		if at, exists := position[r.ID]; exists {
			items[at] = r
			continue
		}
		position[r.ID] = len(items)
		items = append(items, r)
	}
	snap, err := build(items)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range deletes {
		if _, err = tx.Exec("DELETE FROM dns_records WHERE id=?", id); err != nil {
			return err
		}
	}
	for _, r := range upserts {
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO dns_records(id,payload) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload", r.ID, string(raw)); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.snapshot.Store(snap)
	return nil
}
