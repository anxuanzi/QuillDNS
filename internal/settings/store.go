// Package settings stores operator-defined resolver configuration in SQLite.
package settings

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/anxuanzi/QuillDNS/internal/config"
	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
	mu sync.Mutex
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.Exec("CREATE TABLE IF NOT EXISTS resolver_settings(key TEXT PRIMARY KEY,value TEXT NOT NULL)"); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}
func (s *Store) Close() error { return s.db.Close() }
func ValidateUpstreams(addresses []string) ([]string, error) {
	if len(addresses) == 0 || len(addresses) > 8 {
		return nil, errors.New("configure between 1 and 8 upstream resolvers")
	}
	out := make([]string, 0, len(addresses))
	seen := make(map[string]bool)
	for _, part := range addresses {
		parsed, err := netip.ParseAddrPort(strings.TrimSpace(part))
		if err != nil || parsed.Port() == 0 {
			return nil, fmt.Errorf("invalid upstream address: %q", part)
		}
		value := parsed.String()
		if seen[value] {
			return nil, errors.New("duplicate upstream address")
		}
		seen[value] = true
		out = append(out, value)
	}
	return out, nil
}
func (s *Store) Upstreams(fallback []string) ([]string, error) {
	var encoded string
	err := s.db.QueryRow("SELECT value FROM resolver_settings WHERE key='upstreams'").Scan(&encoded)
	if err == sql.ErrNoRows {
		return ValidateUpstreams(fallback)
	}
	if err != nil {
		return nil, err
	}
	var addresses []string
	if err = json.Unmarshal([]byte(encoded), &addresses); err != nil {
		return nil, err
	}
	return ValidateUpstreams(addresses)
}
func (s *Store) SaveUpstreams(addresses []string) error {
	normalized, err := ValidateUpstreams(addresses)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec("INSERT INTO resolver_settings(key,value) VALUES('upstreams',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", string(encoded))
	return err
}

// LogRetention is how long, and how many rows of, raw query history is kept.
type LogRetention struct {
	Days    int `json:"retention_days"`
	MaxRows int `json:"max_rows"`
}

// ValidateLogRetention applies the same bounds as the startup configuration.
func ValidateLogRetention(r LogRetention) error {
	if r.Days < config.MinLogRetentionDays || r.Days > config.MaxLogRetentionDays {
		return fmt.Errorf("retention must be between %d and %d days", config.MinLogRetentionDays, config.MaxLogRetentionDays)
	}
	if r.MaxRows < config.MinLogMaxRows || r.MaxRows > config.MaxLogMaxRows {
		return fmt.Errorf("row limit must be between %d and %d rows", config.MinLogMaxRows, config.MaxLogMaxRows)
	}
	return nil
}

// LogRetention returns the retention saved from the console. found is false
// when none was saved, or the saved one is no longer valid, and the startup
// configuration applies.
func (s *Store) LogRetention() (retention LogRetention, found bool, err error) {
	var encoded string
	err = s.db.QueryRow("SELECT value FROM resolver_settings WHERE key='log_retention'").Scan(&encoded)
	if err == sql.ErrNoRows {
		return LogRetention{}, false, nil
	}
	if err != nil {
		return LogRetention{}, false, err
	}
	if json.Unmarshal([]byte(encoded), &retention) != nil || ValidateLogRetention(retention) != nil {
		return LogRetention{}, false, nil
	}
	return retention, true, nil
}

// SaveLogRetention persists a retention that then takes precedence over the
// startup configuration.
func (s *Store) SaveLogRetention(r LogRetention) error {
	if err := ValidateLogRetention(r); err != nil {
		return err
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec("INSERT INTO resolver_settings(key,value) VALUES('log_retention',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", string(encoded))
	return err
}

// ClearLogRetention forgets the saved retention so the startup configuration
// applies again.
func (s *Store) ClearLogRetention() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec("DELETE FROM resolver_settings WHERE key='log_retention'")
	return err
}
