package cctv

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const gatewayVersion = "go-1.2.9"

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

	// refresh.go cached state
	info            *PlayInfo
	infoAt          time.Time
	infoShift       bool
	verifiedBase    string
	verifiedAt      time.Time
	activeUntil     time.Time
	refresherActive bool

	// high-bitrate device path backoff
	devFailCount int
	devRetryAt   time.Time

	// normalized HLS timeline (media sequence continuity across source switches)
	tlMu sync.Mutex
	tl   playlistTimeline

	// rolling bkliveinfo merge window (protected by mu)
	bkw []bkWindowSeg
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
	dev       *deviceResolver
	liveSeq   atomic.Uint64

	// zap debounce (original ysp-live behavior): non-4K channels start on
	// 1080p bkliveinfo and upgrade to device high-bitrate after staying tuned.
	zapDebounce        time.Duration
	zapMu              sync.Mutex
	zapLastChannel     string
	zapTimes           map[string]time.Time
	zapLastAccess      map[string]time.Time
	zapPendingChannels map[string]bool
	zapGenerations     map[string]int

	segMu       sync.Mutex
	segHeaders  map[string]map[string]string
	segAlts     map[string][]string
	segNext     map[string]string
	prefetching map[string]chan struct{}
	hostBad     map[string]time.Time
	mountPath   string

	logMu   sync.Mutex
	logRing []string
}

// NewGateway builds a gateway handler with an in-memory segment cache.
func NewGateway(port int, publicURL, epgURL string, cacheMB int) *Gateway {
	g := &Gateway{
		port:               port,
		publicURL:          strings.TrimRight(publicURL, "/"),
		epgURL:             epgURL,
		cache:              newSegmentCache(cacheMB),
		started:            time.Now(),
		states:             map[string]*chanState{},
		segHeaders:         map[string]map[string]string{},
		segAlts:            map[string][]string{},
		segNext:            map[string]string{},
		prefetching:        map[string]chan struct{}{},
		hostBad:            map[string]time.Time{},
		zapDebounce:        zapDebounceFromEnv(),
		zapTimes:           map[string]time.Time{},
		zapLastAccess:      map[string]time.Time{},
		zapPendingChannels: map[string]bool{},
		zapGenerations:     map[string]int{},
	}
	for i := range Catalog {
		ch := &Catalog[i]
		g.states[ch.Slug] = &chanState{ch: ch, mode: "idle"}
	}
	g.client = newPlaylistClient()
	g.segClient = newSegmentClient()
	g.dev = newDeviceResolver(g)
	g.logf("央视频 Go 网关启动：%d 路频道，分片缓存 %dMB", len(Catalog), cacheMB)
	return g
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

// SetDeviceStatePath configures where the high-bitrate device identity is
// persisted between restarts.
func (g *Gateway) SetDeviceStatePath(path string) {
	if g.dev != nil {
		g.dev.setStatePath(path)
	}
}

// WarmDevice starts asynchronous high-bitrate session bootstrap.
func (g *Gateway) WarmDevice() {
	if g.dev != nil {
		go g.dev.Warm()
	}
}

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
		"User-Agent":      "qqlive",
		"Referer":         "https://live.cctv.cn/",
		"Accept":          "*/*",
		"Accept-Encoding": "identity",
	}
	for k, v := range extra {
		if v != "" {
			h[k] = v
		}
	}
	return h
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

func stringsContainsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
