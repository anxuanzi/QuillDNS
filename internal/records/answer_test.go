package records

import (
	"path/filepath"
	"testing"

	"github.com/miekg/dns"
)

func openAnswerStore(t *testing.T, items ...Record) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "records.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err = s.Apply(items, nil); err != nil {
		t.Fatal(err)
	}
	return s
}

// A name that holds a local record of one type must report that it exists
// when asked for another type, so the resolver can answer NODATA instead of
// forwarding the question to a public upstream that answers NXDOMAIN.
func TestAnswerDistinguishesNoDataFromUnknownName(t *testing.T) {
	s := openAnswerStore(t,
		Record{ID: "a", Name: "db.internal.example", Type: "A", Value: "10.0.0.5", TTL: 300, Enabled: true},
		Record{ID: "txt", Name: "db.internal.example", Type: "TXT", Value: "owner=data", TTL: 45, Enabled: true},
		Record{ID: "off", Name: "old.internal.example", Type: "A", Value: "10.0.0.6", TTL: 60, Enabled: false},
		Record{ID: "alias", Name: "www.internal.example", Type: "CNAME", Value: "db.internal.example", TTL: 60, Enabled: true},
	)

	found := s.Answer("DB.internal.example", dns.TypeA)
	if !found.Exists || len(found.Records) != 1 || found.Records[0].(*dns.A).A.String() != "10.0.0.5" {
		t.Fatalf("A answer: %+v", found)
	}

	nodata := s.Answer("db.internal.example.", dns.TypeAAAA)
	if !nodata.Exists || len(nodata.Records) != 0 {
		t.Fatalf("AAAA at a local name must be NODATA: %+v", nodata)
	}
	if nodata.MinTTL != 45 {
		t.Fatalf("negative TTL should be the lowest TTL at the name, got %d", nodata.MinTTL)
	}

	if unknown := s.Answer("public.example.org", dns.TypeAAAA); unknown.Exists || len(unknown.Records) != 0 {
		t.Fatalf("unknown name must not exist: %+v", unknown)
	}
	if disabled := s.Answer("old.internal.example", dns.TypeAAAA); disabled.Exists {
		t.Fatalf("a disabled record must not make its name exist: %+v", disabled)
	}
	if below := s.Answer("x.db.internal.example", dns.TypeA); below.Exists {
		t.Fatalf("a name below a local name is not local: %+v", below)
	}

	alias := s.Answer("www.internal.example", dns.TypeAAAA)
	if !alias.Exists || len(alias.Records) != 1 || alias.Records[0].Header().Rrtype != dns.TypeCNAME {
		t.Fatalf("a CNAME answers every type: %+v", alias)
	}
}

// ANY at a local name returns the local records rather than an empty answer
// that would claim the name holds nothing.
func TestAnswerANYReturnsEveryLocalRRset(t *testing.T) {
	s := openAnswerStore(t,
		Record{ID: "a", Name: "db.internal.example", Type: "A", Value: "10.0.0.5", TTL: 300, Enabled: true},
		Record{ID: "txt", Name: "db.internal.example", Type: "TXT", Value: "owner=data", TTL: 45, Enabled: true},
	)
	any := s.Answer("db.internal.example", dns.TypeANY)
	if !any.Exists || len(any.Records) != 2 {
		t.Fatalf("ANY answer: %+v", any)
	}
	if any.Records[0].Header().Rrtype != dns.TypeA || any.Records[1].Header().Rrtype != dns.TypeTXT {
		t.Fatalf("ANY answer must be ordered by type: %v", any.Records)
	}
}
