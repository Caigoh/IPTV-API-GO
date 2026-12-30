// Package iptype classifies playlist hosts as IPv4 or IPv6 and detects local
// IPv6 connectivity for protocol-preference ordering.
package iptype

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

var (
	mu    sync.RWMutex
	cache = map[string]string{}

	v6Once sync.Once
	v6OK   bool
)

// OfURL returns "ipv4" or "ipv6" for a playlist URL.
func OfURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "ipv4"
	}
	return OfHost(u.Hostname())
}

// OfHost classifies a host literal or hostname. Hostnames with an A record are
// treated as IPv4; AAAA-only hosts are IPv6; DNS failures fall back to IPv4.
func OfHost(host string) string {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	if host == "" {
		return "ipv4"
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Is6() && !addr.Is4In6() {
			return "ipv6"
		}
		return "ipv4"
	}
	key := strings.ToLower(host)
	mu.RLock()
	v, ok := cache[key]
	mu.RUnlock()
	if ok {
		return v
	}
	res := lookup(key)
	mu.Lock()
	cache[key] = res
	mu.Unlock()
	return res
}

func lookup(host string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return "ipv4"
	}
	hasV4, hasV6 := false, false
	for _, a := range addrs {
		if a.IP.To4() != nil {
			hasV4 = true
		} else if a.IP.To16() != nil {
			hasV6 = true
		}
	}
	if hasV4 || !hasV6 {
		return "ipv4"
	}
	return "ipv6"
}

// IPv6Supported performs a quick cached probe for local IPv6 connectivity.
func IPv6Supported() bool {
	v6Once.Do(func() {
		c, err := net.DialTimeout("tcp6", "[2400:3200::1]:53", 700*time.Millisecond)
		if err == nil {
			v6OK = true
			_ = c.Close()
		}
	})
	return v6OK
}

// ExpandPreference normalizes ipv_type_prefer into an ordered ipv4/ipv6 list.
// Empty means no preference (all types allowed); auto expands by connectivity.
func ExpandPreference(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		if (v == "ipv4" || v == "ipv6") && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for _, v := range list {
		v = strings.ToLower(strings.TrimSpace(v))
		switch v {
		case "auto":
			if IPv6Supported() {
				add("ipv6")
				add("ipv4")
			} else {
				add("ipv4")
				add("ipv6")
			}
		case "ipv4", "ipv6":
			add(v)
		}
	}
	return out
}
