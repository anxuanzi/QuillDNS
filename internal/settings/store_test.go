package settings

import (
	"path/filepath"
	"testing"
)

func TestUpstreamsPersistAndValidate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := s.Upstreams([]string{"1.1.1.1:53"})
	if err != nil || len(addresses) != 1 {
		t.Fatalf("%v %v", addresses, err)
	}
	if err = s.SaveUpstreams([]string{"8.8.8.8:53", "[2606:4700:4700::1111]:53"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	addresses, err = s.Upstreams(nil)
	if err != nil || len(addresses) != 2 {
		t.Fatalf("saved upstreams %v %v", addresses, err)
	}
	for _, invalid := range [][]string{{}, {":53"}, {"not-a-host:53"}, {"1.1.1.1:53", "1.1.1.1:53"}, {"127.0.0.1:0"}} {
		if err = s.SaveUpstreams(invalid); err == nil {
			t.Errorf("accepted invalid addresses: %v", invalid)
		}
	}
}

func TestLogRetentionPersistsValidatesAndResets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.LogRetention(); err != nil || found {
		t.Fatalf("fresh store reports a saved retention: %v %v", found, err)
	}
	for _, invalid := range []LogRetention{{Days: 0, MaxRows: 100_000}, {Days: 366, MaxRows: 100_000}, {Days: 7, MaxRows: 999}, {Days: 7, MaxRows: 50_000_001}} {
		if err = s.SaveLogRetention(invalid); err == nil {
			t.Errorf("accepted invalid retention %+v", invalid)
		}
	}
	if err = s.SaveLogRetention(LogRetention{Days: 14, MaxRows: 2_000_000}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	saved, found, err := s.LogRetention()
	if err != nil || !found || saved.Days != 14 || saved.MaxRows != 2_000_000 {
		t.Fatalf("saved retention %+v %v %v", saved, found, err)
	}
	if err = s.ClearLogRetention(); err != nil {
		t.Fatal(err)
	}
	if _, found, _ = s.LogRetention(); found {
		t.Fatal("retention still saved after reset")
	}
}
