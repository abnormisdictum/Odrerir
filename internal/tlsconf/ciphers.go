package tlsconf

import (
	"crypto/tls"
	_ "unsafe" // for go:linkname
)

// Go does not let programs choose TLS 1.3 cipher suites, and it prefers
// AES-128-GCM. We want only 256-bit keys (AES-256-GCM, ChaCha20-Poly1305),
// which keep a 128-bit margin against Grover's quantum search.
//
// The two lists below are Go's own preference lists. The Go team keeps them
// reachable by name on purpose (go.dev/issue/67401), so this is a supported,
// if unusual, way to change them. TestOnly256BitCiphers fails if a future
// Go release stops honouring it.

//go:linkname defaultCipherSuitesTLS13 crypto/tls.defaultCipherSuitesTLS13
var defaultCipherSuitesTLS13 []uint16

//go:linkname defaultCipherSuitesTLS13NoAES crypto/tls.defaultCipherSuitesTLS13NoAES
var defaultCipherSuitesTLS13NoAES []uint16

func init() {
	defaultCipherSuitesTLS13 = []uint16{tls.TLS_AES_256_GCM_SHA384, tls.TLS_CHACHA20_POLY1305_SHA256}
	defaultCipherSuitesTLS13NoAES = []uint16{tls.TLS_CHACHA20_POLY1305_SHA256, tls.TLS_AES_256_GCM_SHA384}
}
