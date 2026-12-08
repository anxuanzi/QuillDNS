package dnsserver

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// scriptedUpstream answers every exchange with whatever reply builds, and
// counts how often the resolver had to forward.
type scriptedUpstream struct {
	calls int
	reply func(req *dns.Msg) *dns.Msg
}

func (u *scriptedUpstream) ExchangeContext(_ context.Context, req *dns.Msg, _ string) (*dns.Msg, time.Duration, error) {
	u.calls++
	return u.reply(req), 0, nil
}

func positive(req *dns.Msg) *dns.Msg {
	r := new(dns.Msg)
	r.SetReply(req)
	r.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: req.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 120}, A: net.IPv4(192, 0, 2, 7)}}
	if opt := req.IsEdns0(); opt != nil {
		r.SetEdns0(4096, opt.Do())
	}
	return r
}

func negative(rcode int, withSOA bool) func(*dns.Msg) *dns.Msg {
	return func(req *dns.Msg) *dns.Msg {
		r := new(dns.Msg)
		r.SetRcode(req, rcode)
		if withSOA {
			r.Ns = []dns.RR{&dns.SOA{Hdr: dns.RR_Header{Name: "example.org.", Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: 900}, Ns: "ns.example.org.", Mbox: "hostmaster.example.org.", Minttl: 30}}
		}
		return r
	}
}

func ednsQuery(name string, do bool) *dns.Msg {
	req := query(name)
	req.SetEdns0(1232, do)
	return req
}

// Go, systemd-resolved and most modern stubs send EDNS(0) on every query. Those
// answers must be cached, and each client must get its own fresh OPT record.
func TestPlainEDNSQueriesAreCached(t *testing.T) {
	upstream := &scriptedUpstream{reply: positive}
	s := newTestServer(t, upstream, []string{"192.0.2.53:53"}, 100)
	ctx := context.Background()
	if _, source := s.resolve(ctx, ednsQuery("svc.example.org", false)); source != "upstream" {
		t.Fatalf("first EDNS query: %s", source)
	}
	second := ednsQuery("svc.example.org", false)
	second.Id = 4242
	answer, source := s.resolve(ctx, second)
	if source != "cache" || upstream.calls != 1 {
		t.Fatalf("repeat EDNS query was not served from cache: %s after %d upstream calls", source, upstream.calls)
	}
	opt := answer.IsEdns0()
	if opt == nil || opt.UDPSize() != 1232 || answer.Id != 4242 {
		t.Fatalf("cached answer must echo the client's own EDNS and id: %v", answer)
	}
	var opts int
	for _, rr := range answer.Extra {
		if rr.Header().Rrtype == dns.TypeOPT {
			opts++
		}
	}
	if opts != 1 {
		t.Fatalf("expected exactly one OPT record, got %d", opts)
	}
	// A client without EDNS shares the entry and must not be handed an OPT.
	plain, source := s.resolve(ctx, query("svc.example.org"))
	if source != "cache" || plain.IsEdns0() != nil {
		t.Fatalf("non-EDNS client: source %s, edns %v", source, plain.IsEdns0())
	}
}

// DNSSEC-requesting queries get RRSIGs the plain cache entry lacks, and
// option-bearing queries (client subnet) get answers specific to the option.
func TestDNSSECAndOptionQueriesBypassCache(t *testing.T) {
	upstream := &scriptedUpstream{reply: positive}
	s := newTestServer(t, upstream, []string{"192.0.2.53:53"}, 100)
	ctx := context.Background()
	s.resolve(ctx, query("svc.example.org"))
	if _, source := s.resolve(ctx, ednsQuery("svc.example.org", true)); source != "upstream" {
		t.Fatalf("DO query served from %s", source)
	}
	withSubnet := ednsQuery("svc.example.org", false)
	withSubnet.IsEdns0().Option = append(withSubnet.IsEdns0().Option, &dns.EDNS0_SUBNET{Code: dns.EDNS0SUBNET, Family: 1, SourceNetmask: 24, Address: net.IPv4(198, 51, 100, 0)})
	if _, source := s.resolve(ctx, withSubnet); source != "upstream" {
		t.Fatalf("client-subnet query served from %s", source)
	}
	if upstream.calls != 3 || s.CacheStats().Entries != 1 {
		t.Fatalf("unexpected forwarding: %d calls, %d entries", upstream.calls, s.CacheStats().Entries)
	}
}

// Internal names usually have an A override and nothing else, so every
// dual-stack client's AAAA lookup is a negative answer. Without negative
// caching each of those is a full upstream round trip.
func TestNegativeAnswersAreCachedWithSOA(t *testing.T) {
	for name, tc := range map[string]struct {
		rcode  int
		soa    bool
		cached bool
	}{
		"NXDOMAIN with SOA":    {dns.RcodeNameError, true, true},
		"NODATA with SOA":      {dns.RcodeSuccess, true, true},
		"NXDOMAIN without SOA": {dns.RcodeNameError, false, false},
		"SERVFAIL":             {dns.RcodeServerFailure, true, false},
	} {
		upstream := &scriptedUpstream{reply: negative(tc.rcode, tc.soa)}
		s := newTestServer(t, upstream, []string{"192.0.2.53:53"}, 100)
		ctx := context.Background()
		first, _ := s.resolve(ctx, query("missing.example.org"))
		second, source := s.resolve(ctx, query("missing.example.org"))
		if (source == "cache") != tc.cached {
			t.Fatalf("%s: second answer came from %s", name, source)
		}
		if second.Rcode != first.Rcode || second.Rcode != tc.rcode {
			t.Fatalf("%s: rcode changed across cache: %d then %d", name, first.Rcode, second.Rcode)
		}
		if tc.cached {
			// The SOA minimum (30s) wins over the SOA record TTL and the 60s cap.
			s.mu.Lock()
			entry := s.cache[key(query("missing.example.org").Question[0])]
			s.mu.Unlock()
			if life := entry.expires.Sub(entry.stored); life != 30*time.Second {
				t.Fatalf("%s: negative entry cached for %s", name, life)
			}
		}
	}
}

func TestFlushCacheEmptiesAndCounts(t *testing.T) {
	upstream := &scriptedUpstream{reply: positive}
	s := newTestServer(t, upstream, []string{"192.0.2.53:53"}, 100)
	ctx := context.Background()
	s.resolve(ctx, query("a.example.org"))
	s.resolve(ctx, query("b.example.org"))
	if removed := s.FlushCache(); removed != 2 || s.CacheStats().Entries != 0 {
		t.Fatalf("flush removed %d, %d entries left", removed, s.CacheStats().Entries)
	}
	if _, source := s.resolve(ctx, query("a.example.org")); source != "upstream" {
		t.Fatalf("flushed name answered from %s", source)
	}
}

// udpWriter captures what ServeDNS writes to a UDP client.
type udpWriter struct {
	dns.ResponseWriter
	written *dns.Msg
}

func (w *udpWriter) RemoteAddr() net.Addr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5353}
}
func (w *udpWriter) WriteMsg(m *dns.Msg) error { w.written = m; return nil }

// An answer too large for the client's UDP buffer must be truncated with TC
// set rather than sent oversized, whatever path produced it.
func TestOversizedUDPAnswerIsTruncated(t *testing.T) {
	upstream := &scriptedUpstream{reply: func(req *dns.Msg) *dns.Msg {
		r := new(dns.Msg)
		r.SetReply(req)
		for i := range 60 {
			r.Answer = append(r.Answer, &dns.A{Hdr: dns.RR_Header{Name: req.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.IPv4(198, 51, 100, byte(i))})
		}
		return r
	}}
	s := newTestServer(t, upstream, []string{"192.0.2.53:53"}, 100)
	if err := s.SetAllowedNetworks("127.0.0.0/8"); err != nil {
		t.Fatal(err)
	}
	plain := &udpWriter{}
	s.ServeDNS(plain, query("big.example.org"))
	if !plain.written.Truncated || plain.written.Len() > dns.MinMsgSize {
		t.Fatalf("non-EDNS UDP answer: truncated=%v len=%d", plain.written.Truncated, plain.written.Len())
	}
	roomy := &udpWriter{}
	s.ServeDNS(roomy, ednsQuery("big.example.org", false))
	if roomy.written.Truncated || len(roomy.written.Answer) != 60 {
		t.Fatalf("EDNS UDP answer within the advertised size was cut: truncated=%v answers=%d", roomy.written.Truncated, len(roomy.written.Answer))
	}
}
