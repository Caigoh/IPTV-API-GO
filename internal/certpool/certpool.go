// Package certpool embeds a standard CA bundle so the static binary can do
// outbound HTTPS even in a minimal container/rootfs without ca-certificates.
package certpool

import (
	"crypto/x509"
	_ "embed"
)

//go:embed ca-certificates.crt
var bundle []byte

func init() {
	pool := x509.NewCertPool()
	if pool.AppendCertsFromPEM(bundle) {
		x509.SetFallbackRoots(pool)
	}
}
