// Package clientip works out which address a request really comes from.
//
// Behind a reverse proxy (such as Pangolin or Traefik) every request
// arrives from the proxy, and the visitor's own address is in the
// X-Forwarded-For header that the proxy adds. Anyone can write that header,
// so it is believed only when the request comes from a proxy the system
// administrator named, and only the part that such proxies added.
package clientip

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Of returns the address r comes from, trusting X-Forwarded-For only as far
// as it was written by the trusted proxies.
func Of(r *http.Request, trusted []netip.Prefix) netip.Addr {
	remote := remoteAddr(r.RemoteAddr)
	if !remote.IsValid() || !inAny(remote, trusted) {
		return remote
	}
	return Pick(remote, forwarded(r.Header.Values("X-Forwarded-For")), trusted)
}

// Pick walks the forwarded chain from the nearest hop outwards and returns
// the first address that is not a trusted proxy. Each proxy appends the
// address it saw, so everything left of that point could be made up by the
// visitor. If every hop is trusted, or an entry is not an address, it
// stops there and returns the last address it could trust.
func Pick(remote netip.Addr, chain []string, trusted []netip.Prefix) netip.Addr {
	got := remote
	for i := len(chain) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(chain[i]))
		if err != nil {
			return got
		}
		got = a.Unmap()
		if !inAny(got, trusted) {
			return got
		}
	}
	return got
}

// Key is what limits count by: the address itself, or for IPv6 its /64
// network, because one connection is usually handed a whole /64 and could
// otherwise switch addresses at will.
func Key(a netip.Addr) string {
	if a.Is6() && !a.Is4In6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}

// ParsePrefixes reads addresses (192.0.2.7) and networks (172.18.0.0/16).
// It returns the first entry that is neither, if any.
func ParsePrefixes(list []string) ([]netip.Prefix, string) {
	out := make([]netip.Prefix, 0, len(list))
	for _, s := range list {
		s = strings.TrimSpace(s)
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p.Masked())
		} else if a, err := netip.ParseAddr(s); err == nil {
			out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
		} else {
			return nil, s
		}
	}
	return out, ""
}

func remoteAddr(s string) netip.Addr {
	host, _, err := net.SplitHostPort(s)
	if err != nil {
		host = s
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap()
}

// forwarded joins every X-Forwarded-For header into one list, in order.
func forwarded(headers []string) []string {
	var out []string
	for _, h := range headers {
		out = append(out, strings.Split(h, ",")...)
	}
	return out
}

func inAny(a netip.Addr, ps []netip.Prefix) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
