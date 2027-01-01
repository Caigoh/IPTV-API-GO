package cctv

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	_ "github.com/Caigoh/IPTV-API-GO/internal/certpool"
)

// ipv4FirstDialContext mirrors the legacy resolver which tries A records before
// AAAA records, avoiding broken IPv6 egress on small routers.
func ipv4FirstDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 25 * time.Second}
	host, _, err := net.SplitHostPort(addr)
	if err == nil && net.ParseIP(host) == nil {
		if conn, err4 := d.DialContext(ctx, "tcp4", addr); err4 == nil {
			return conn, nil
		}
	}
	return d.DialContext(ctx, network, addr)
}

// newCCTVTransport matches the legacy Python HTTP/1.1 client: bounded keep-alive
// pool (2 per origin, 25s TTL), IPv4-first DNS, no automatic proxy, no HTTP/2,
// and no hidden gzip negotiation.
func newCCTVTransport(keepAlive bool) *http.Transport {
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           ipv4FirstDialContext,
		ForceAttemptHTTP2:     false,
		TLSNextProto:          map[string]func(string, *tls.Conn) http.RoundTripper{},
		DisableCompression:    true,
		DisableKeepAlives:     !keepAlive,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	if keepAlive {
		tr.MaxIdleConns = 32
		tr.MaxIdleConnsPerHost = 4
		tr.IdleConnTimeout = 60 * time.Second
	}
	return tr
}

func newPlaylistClient() *http.Client {
	return &http.Client{
		Timeout:       15 * time.Second,
		Transport:     newCCTVTransport(true),
		CheckRedirect: cctvRedirectPolicy,
	}
}

func newSegmentClient() *http.Client {
	// Segment downloads reuse pooled keep-alive connections; a fresh TLS
	// handshake per 5s segment added ~1s latency on small routers.
	return &http.Client{
		Timeout:       15 * time.Second,
		Transport:     newCCTVTransport(true),
		CheckRedirect: cctvRedirectPolicy,
	}
}

// cctvRedirectPolicy limits hops and strips signed playback headers whenever a
// redirect crosses origins, like the legacy manual redirect loop.
func cctvRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) >= 4 {
		return fmt.Errorf("too many redirects")
	}
	if !IsValidMediaURL(req.URL.String()) {
		return fmt.Errorf("redirect target not allowed")
	}
	if len(via) > 0 && !sameOrigin(via[len(via)-1].URL, req.URL) {
		for _, k := range []string{"UID", "APPID", "APPRANDOMSTR", "APPSIGN", "Referer"} {
			req.Header.Del(k)
		}
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func urlHostLower(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func hostNeedsSignedHeaders(host string) bool {
	h := strings.ToLower(host)
	return strings.Contains(h, "liveali") || strings.Contains(h, "liveten")
}
