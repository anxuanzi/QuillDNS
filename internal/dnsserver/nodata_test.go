package dnsserver

import (
	"context"
	"testing"

	"github.com/anxuanzi/QuillDNS/internal/records"
	"github.com/miekg/dns"
)

func typedQuery(name string, qtype uint16) *dns.Msg {
	req := new(dns.Msg)
	req.SetQuestion(dns.Fqdn(name), qtype)
	req.RecursionDesired = true
	return req
}

func saveRecords(t *testing.T, s *Server, items ...records.Record) {
	t.Helper()
	if err := s.Records.Apply(items, nil); err != nil {
		t.Fatal(err)
	}
}

// A private name with an A record and no AAAA must answer AAAA with NOERROR
// and an empty answer, locally. Forwarding it lets a public upstream report
// NXDOMAIN for a name QuillDNS holds, which musl getaddrinfo treats as a
// failure of the whole lookup.
func TestLocalNameWithoutQueriedTypeAnswersNoData(t *testing.T) {
	upstream := &scriptedUpstream{reply: negative(dns.RcodeNameError, true)}
	s := newTestServer(t, upstream, []string{"192.0.2.53:53"}, 100)
	saveRecords(t, s, records.Record{ID: "db", Name: "db.internal.example", Type: "A", Value: "10.0.0.5", TTL: 300, Enabled: true})

	for _, qtype := range []uint16{dns.TypeAAAA, dns.TypeHTTPS, dns.TypeMX} {
		req := typedQuery("DB.Internal.Example", qtype)
		req.SetEdns0(1232, false)
		r, source := s.resolve(context.Background(), req)
		if source != "local" || r.Rcode != dns.RcodeSuccess || len(r.Answer) != 0 {
			t.Fatalf("%s: got %s rcode %s answers %v", dns.TypeToString[qtype], source, dns.RcodeToString[r.Rcode], r.Answer)
		}
		if len(r.Ns) != 1 {
			t.Fatalf("%s: NODATA needs one SOA in the authority section, got %v", dns.TypeToString[qtype], r.Ns)
		}
		soa, ok := r.Ns[0].(*dns.SOA)
		if !ok {
			t.Fatalf("%s: authority record is %T", dns.TypeToString[qtype], r.Ns[0])
		}
		// The SOA owner must cover the question name or resolvers discard it.
		if !dns.IsSubDomain(soa.Hdr.Name, req.Question[0].Name) {
			t.Fatalf("SOA owner %s does not cover %s", soa.Hdr.Name, req.Question[0].Name)
		}
		// RFC 2308: the negative TTL is min(SOA TTL, MINIMUM); capped like upstream negatives.
		if soa.Hdr.Ttl != maxNegativeTTL || soa.Minttl != maxNegativeTTL {
			t.Fatalf("SOA TTL %d minimum %d, want %d", soa.Hdr.Ttl, soa.Minttl, maxNegativeTTL)
		}
		if r.Question[0].Name != req.Question[0].Name || r.Id != req.Id || r.IsEdns0() == nil {
			t.Fatalf("reply must echo the question, ID and EDNS: %v", r)
		}
		if _, err := r.Pack(); err != nil {
			t.Fatalf("NODATA reply does not pack: %v", err)
		}
	}
	if upstream.calls != 0 {
		t.Fatalf("a local name was forwarded %d times", upstream.calls)
	}
}

// Records with a TTL shorter than the negative cap keep their own TTL, so a
// newly added type becomes visible as soon as the existing records expire.
func TestLocalNoDataTTLFollowsShortRecordTTL(t *testing.T) {
	s := newTestServer(t, &scriptedUpstream{reply: positive}, []string{"192.0.2.53:53"}, 100)
	saveRecords(t, s, records.Record{ID: "db", Name: "db.internal.example", Type: "A", Value: "10.0.0.5", TTL: 15, Enabled: true})
	r, _ := s.resolve(context.Background(), typedQuery("db.internal.example", dns.TypeAAAA))
	if len(r.Ns) != 1 {
		t.Fatalf("expected one SOA, got %v", r.Ns)
	}
	if soa, ok := r.Ns[0].(*dns.SOA); !ok || soa.Hdr.Ttl != 15 || soa.Minttl != 15 {
		t.Fatalf("authority %v, want an SOA with TTL and minimum 15", r.Ns[0])
	}
}

func TestLocalNoDataLeavesOtherNamesAlone(t *testing.T) {
	upstream := &scriptedUpstream{reply: positive}
	s := newTestServer(t, upstream, []string{"192.0.2.53:53"}, 100)
	saveRecords(t, s,
		records.Record{ID: "alias", Name: "www.internal.example", Type: "CNAME", Value: "db.internal.example", TTL: 60, Enabled: true},
		records.Record{ID: "off", Name: "old.internal.example", Type: "A", Value: "10.0.0.6", TTL: 60, Enabled: false},
	)
	ctx := context.Background()

	r, source := s.resolve(ctx, typedQuery("www.internal.example", dns.TypeAAAA))
	if source != "local" || len(r.Answer) != 1 || r.Answer[0].Header().Rrtype != dns.TypeCNAME {
		t.Fatalf("a CNAME must still answer every type: %s %v", source, r.Answer)
	}
	if _, source = s.resolve(ctx, typedQuery("public.example.org", dns.TypeAAAA)); source != "upstream" {
		t.Fatalf("an unknown name must forward, got %s", source)
	}
	if _, source = s.resolve(ctx, typedQuery("old.internal.example", dns.TypeAAAA)); source != "upstream" {
		t.Fatalf("a disabled record must not keep its name local, got %s", source)
	}
	if upstream.calls != 2 {
		t.Fatalf("expected 2 forwards, got %d", upstream.calls)
	}
}

// A NODATA answer for a name that was cached as an upstream NXDOMAIN before
// the local record existed must win over the stale cache entry.
func TestLocalNoDataBeatsStaleNegativeCache(t *testing.T) {
	s := newTestServer(t, &scriptedUpstream{reply: negative(dns.RcodeNameError, true)}, []string{"192.0.2.53:53"}, 100)
	ctx := context.Background()
	if r, _ := s.resolve(ctx, typedQuery("db.internal.example", dns.TypeAAAA)); r.Rcode != dns.RcodeNameError {
		t.Fatalf("setup: expected NXDOMAIN, got %s", dns.RcodeToString[r.Rcode])
	}
	saveRecords(t, s, records.Record{ID: "db", Name: "db.internal.example", Type: "A", Value: "10.0.0.5", TTL: 300, Enabled: true})
	r, source := s.resolve(ctx, typedQuery("db.internal.example", dns.TypeAAAA))
	if source != "local" || r.Rcode != dns.RcodeSuccess {
		t.Fatalf("got %s %s", source, dns.RcodeToString[r.Rcode])
	}
}

// The query log must show a local NOERROR, not an upstream NXDOMAIN.
func TestLocalNoDataIsLoggedAsLocalNoError(t *testing.T) {
	s := newTestServer(t, &scriptedUpstream{reply: negative(dns.RcodeNameError, true)}, []string{"192.0.2.53:53"}, 100)
	if err := s.SetAllowedNetworks("127.0.0.0/8"); err != nil {
		t.Fatal(err)
	}
	saveRecords(t, s, records.Record{ID: "db", Name: "db.internal.example", Type: "A", Value: "10.0.0.5", TTL: 300, Enabled: true})
	w := &udpWriter{}
	s.ServeDNS(w, typedQuery("db.internal.example", dns.TypeAAAA))
	if w.written == nil || w.written.Rcode != dns.RcodeSuccess {
		t.Fatalf("reply: %v", w.written)
	}
	events := s.Logs.Events(10)
	if len(events) != 1 || events[0].Source != "local" || events[0].Rcode != "NOERROR" {
		t.Fatalf("logged %+v", events)
	}
}
