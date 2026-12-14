// Package safehttp makes an HTTP client for calls to outside services
// (identity providers) that cannot be pointed at internal addresses.
// An organization admin types the identity provider's URL, so without this
// guard they could make the server probe its own network (SSRF).
package safehttp

import (
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"syscall"
	"time"
)

var errBlocked = errors.New("safehttp: address not allowed")

// Public reports whether ip is a public unicast address.
func Public(ip net.IP) bool {
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() ||
		ip.Equal(net.IPv4bcast) || isCGNAT(ip))
}

func isCGNAT(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64
}

// control runs after DNS resolution, on the address actually dialled, so
// DNS rebinding cannot slip past it.
func control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !Public(ip) {
		return errBlocked
	}
	return nil
}

// Client returns a client that only reaches public HTTPS addresses.
// Outside services choose their own key exchange, so the hybrid
// post-quantum group is preferred but classical X25519 is allowed.
func Client() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: control}
	tr := &http.Transport{
		DialContext:         dialer.DialContext,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256}},
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConns:        10,
		IdleConnTimeout:     60 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) >= 3 {
				return errBlocked
			}
			return nil
		},
	}
}
