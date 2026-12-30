package cctv

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const gatewayVersion = "go-1.2.0"

type chanState struct {
	ch        *Channel
	refreshMu sync.Mutex
	mu        sync.Mutex
	raw       string
	base      string
	fetchTime time.Time
	lastOK    time.Time
	lastErr   string
	mode      string
	failCount int
	retryAt   time.Time
}

// Gateway is the native Go Yangshipin HTTP handler. It is reusable standalone
// or mounted behind another mux.
type Gateway struct {
	port      int
	publicURL string
	epgURL    string
	cache     *segmentCache
	started   time.Time
	client    *http.Client
	segClient *http.Client
	states    map[string]*chanState

	segMu      sync.Mutex
	segHeaders map[string]map[string]string
	segAlts    map[string][]string
	hostBad    map[string]time.Time
	mountPath  string

	logMu   sync.Mutex
	logRing []string
}

// NewGateway builds a gateway handler with an in-memory segment cache.
func NewGateway(port int, publicURL, epgURL string, cacheMB int) *Gateway {
	g := &Gateway{
		port:       port,
		publicURL:  strings.TrimRight(publicURL, "/"),
		epgURL:     epgURL,
		cache:      newSegmentCache(cacheMB),
		started:    time.Now(),
		states:     map[string]*chanState{},
		segHeaders: map[string]map[string]string{},
		segAlts:    map[string][]string{},
		hostBad:    map[string]time.Time{},
	}
	for i := range Catalog {
		ch := &Catalog[i]
		g.states[ch.Slug] = &chanState{ch: ch, mode: "idle"}
	}
	g.client = &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:                 nil,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       60 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
		},
		CheckRedirect: checkMediaRedirect,
	}
	// Segmentation CDN rejects segment requests reusing the playlist's
	// keep-alive connection with 403; use a dedicated no-keepalive client.
	g.segClient = &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:                 nil,
			DisableKeepAlives:     true,
			TLSHandshakeTimeout:   6 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
		},
		CheckRedirect: checkMediaRedirect,
	}
	g.logf("央视频 Go 网关启动：%d 路频道，分片缓存 %dMB", len(Catalog), cacheMB)
	return g
}

func checkMediaRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("too many redirects")
	}
	if !IsValidMediaURL(req.URL.String()) {
		return fmt.Errorf("redirect target not allowed")
	}
	return nil
}

func (g *Gateway) logf(format string, args ...any) {
	msg := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	g.logMu.Lock()
	g.logRing = append(g.logRing, msg)
	if len(g.logRing) > 60 {
		g.logRing = g.logRing[len(g.logRing)-60:]
	}
	g.logMu.Unlock()
}

func (g *Gateway) recentLogs() []string {
	g.logMu.Lock()
	defer g.logMu.Unlock()
	out := append([]string(nil), g.logRing...)
	if len(out) > 30 {
		out = out[len(out)-30:]
	}
	return out
}

// SetMountPath sets the public path prefix where this handler is mounted.
func (g *Gateway) SetMountPath(prefix string) {
	prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
	if prefix != "" && !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	g.mountPath = prefix
}

// MountPath returns the configured public path prefix.
func (g *Gateway) MountPath() string { return g.mountPath }

func (g *Gateway) baseFor(r *http.Request) string {
	if g.publicURL != "" {
		return g.publicURL
	}
	proto := "http"
	if r.TLS != nil {
		proto = "https"
	}
	if p := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); p == "http" || p == "https" {
		proto = p
	}
	host := r.Host
	if host == "" {
		host = fmt.Sprintf("127.0.0.1:%d", g.port)
	}
	return proto + "://" + host + g.mountPath
}

func (g *Gateway) mediaHeaders(extra map[string]string) map[string]string {
	h := map[string]string{
		"User-Agent": "qqlive",
		"Referer":    "https://live.cctv.cn/",
		"Accept":     "*/*",
	}
	for k, v := range extra {
		if v != "" {
			h[k] = v
		}
	}
	return h
}

func (g *Gateway) fetchFresh(ctx context.Context, ch *Channel) (raw, finalURL string, headers map[string]string, alts []string, err error) {
	var lastErr error
	for round := 0; round < 2; round++ {
		if round > 0 {
			select {
			case <-ctx.Done():
				return "", "", nil, nil, ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
		}
		info, e := FetchPlayInfo(ctx, ch, 0)
		if e != nil {
			lastErr = e
			continue
		}
		for _, u := range g.orderURLs(info.URLs) {
			body, fu, e := g.fetchMediaPlaylist(ctx, u, info.Headers, 0)
			if e != nil {
				lastErr = e
				continue
			}
			return body, fu, info.Headers, info.URLs, nil
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有可用上游地址")
	}
	return "", "", nil, nil, lastErr
}

func (g *Gateway) getPlaylist(ctx context.Context, st *chanState) (string, string, error) {
	st.mu.Lock()
	raw, base, fetched, retryAt, lastErrOld := st.raw, st.base, st.fetchTime, st.retryAt, st.lastErr
	st.mu.Unlock()
	if raw != "" && time.Since(fetched) < 3*time.Second {
		return raw, base, nil
	}
	if !retryAt.IsZero() && time.Now().Before(retryAt) {
		if raw != "" {
			return raw, base, nil
		}
		if lastErrOld != "" {
			return "", "", fmt.Errorf("%s", lastErrOld)
		}
		return "", "", fmt.Errorf("上游暂时不可用，稍后重试")
	}
	st.refreshMu.Lock()
	defer st.refreshMu.Unlock()
	st.mu.Lock()
	raw, base, fetched, retryAt = st.raw, st.base, st.fetchTime, st.retryAt
	st.mu.Unlock()
	if raw != "" && time.Since(fetched) < 3*time.Second {
		return raw, base, nil
	}
	if !retryAt.IsZero() && time.Now().Before(retryAt) {
		if raw != "" {
			return raw, base, nil
		}
		return "", "", fmt.Errorf("%s", lastErrOld)
	}
	raw, base, headers, alts, err := g.fetchFresh(ctx, st.ch)
	now := time.Now()
	if err == nil {
		st.mu.Lock()
		st.raw, st.base, st.fetchTime, st.lastOK, st.lastErr, st.mode = raw, base, now, now, "", "go-bkliveinfo"
		st.failCount, st.retryAt = 0, time.Time{}
		st.mu.Unlock()
		g.rememberHeaders(base, raw, headers, alts)
		g.logf("%s 刷新成功", st.ch.Slug)
		return raw, base, nil
	}
	st.mu.Lock()
	st.lastErr = err.Error()
	st.failCount++
	wait := time.Duration(5<<minInt(st.failCount-1, 3)) * time.Second
	if wait > 40*time.Second {
		wait = 40 * time.Second
	}
	st.retryAt = now.Add(wait)
	oldRaw, oldBase := st.raw, st.base
	st.mu.Unlock()
	g.logf("%s 刷新失败（%v 后重试）: %v", st.ch.Slug, wait, err)
	if oldRaw != "" {
		return oldRaw, oldBase, nil
	}
	return "", "", err
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/":
		g.handleRoot(w, r)
	case path == "/favicon.ico":
		w.WriteHeader(http.StatusNoContent)
	case path == "/health":
		g.handleHealth(w, r)
	case path == "/diag":
		g.handleDiag(w, r)
	case path == "/all.m3u":
		g.handleAllM3U(w, r)
	case path == "/proxy.ts" || path == "/proxy":
		g.handleProxy(w, r)
	case strings.HasSuffix(path, ".m3u8"):
		g.handleChannelPlaylist(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (g *Gateway) markHostBad(host string) {
	if host == "" {
		return
	}
	g.segMu.Lock()
	g.hostBad[host] = time.Now().Add(45 * time.Second)
	g.segMu.Unlock()
}

func (g *Gateway) hostIsBad(host string) bool {
	g.segMu.Lock()
	until, ok := g.hostBad[host]
	if ok && time.Now().After(until) {
		delete(g.hostBad, host)
		ok = false
	}
	g.segMu.Unlock()
	return ok
}

func (g *Gateway) orderURLs(urls []string) []string {
	out := make([]string, len(urls))
	copy(out, urls)
	sort.SliceStable(out, func(i, j int) bool {
		return !g.hostIsBad(hostOnly(out[i])) && g.hostIsBad(hostOnly(out[j]))
	})
	return out
}
