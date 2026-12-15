package clientip

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func mustPrefixes(t *testing.T, list ...string) []netip.Prefix {
	t.Helper()
	ps, bad := ParsePrefixes(list)
	if bad != "" {
		t.Fatalf("bad prefix %q", bad)
	}
	return ps
}

func TestOf(t *testing.T) {
	proxy := mustPrefixes(t, "172.18.0.0/16")
	cases := []struct {
		name, remote string
		xff          []string
		trusted      []netip.Prefix
		want         string
	}{
		{"no proxy set: header ignored", "203.0.113.9:5000", []string{"198.51.100.1"}, nil, "203.0.113.9"},
		{"not from the proxy: header ignored", "203.0.113.9:5000", []string{"198.51.100.1"}, proxy, "203.0.113.9"},
		{"from the proxy", "172.18.0.5:5000", []string{"198.51.100.1"}, proxy, "198.51.100.1"},
		{"spoofed entry left of the real one", "172.18.0.5:5000", []string{"10.0.0.1, 198.51.100.1"}, proxy, "198.51.100.1"},
		{"two proxies", "172.18.0.5:5000", []string{"198.51.100.1, 172.18.0.9"}, proxy, "198.51.100.1"},
		{"several headers", "172.18.0.5:5000", []string{"1.1.1.1", "198.51.100.1"}, proxy, "198.51.100.1"},
		{"no header from the proxy", "172.18.0.5:5000", nil, proxy, "172.18.0.5"},
		{"garbage stops the walk", "172.18.0.5:5000", []string{"198.51.100.1, nonsense"}, proxy, "172.18.0.5"},
		{"IPv6 visitor", "172.18.0.5:5000", []string{"2001:db8::1"}, proxy, "2001:db8::1"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := Of(r, c.trusted).String(); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestKey(t *testing.T) {
	if Key(netip.MustParseAddr("2001:db8:1:2:aaaa::1")) != Key(netip.MustParseAddr("2001:db8:1:2:bbbb::9")) {
		t.Error("one IPv6 /64 must count as one visitor")
	}
	if Key(netip.MustParseAddr("2001:db8:1:3::1")) == Key(netip.MustParseAddr("2001:db8:1:2::1")) {
		t.Error("different /64s must count separately")
	}
	if Key(netip.MustParseAddr("192.0.2.7")) != "192.0.2.7" {
		t.Error("IPv4 addresses count one by one")
	}
}

func TestParsePrefixes(t *testing.T) {
	ps, bad := ParsePrefixes([]string{" 192.0.2.7 ", "172.18.0.1/16", "::ffff:10.0.0.1"})
	if bad != "" || ps[0].String() != "192.0.2.7/32" || ps[1].String() != "172.18.0.0/16" || ps[2].String() != "10.0.0.1/32" {
		t.Fatalf("got %v %q", ps, bad)
	}
	if _, bad := ParsePrefixes([]string{"example.org"}); bad != "example.org" {
		t.Fatal("a name is not an address")
	}
}
