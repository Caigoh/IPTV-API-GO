package live

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var uriAttrRe = regexp.MustCompile(`URI="([^"]+)"`)

type playlist struct {
	mediaURL *url.URL
	text     string
	segments []string
}

// Manager loads the manifest written by the update engine and serves proxied,
// tiered HLS playlists and segments.
type Manager struct {
	path         string
	loopbackBase string

	mu      sync.RWMutex
	man     *Manifest
	modTime time.Time
	active  map[string]int

	client *http.Client
}

func NewManager(path, loopbackBase string) *Manager {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     false,
		DisableCompression:    true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &Manager{
		path:         path,
		loopbackBase: strings.TrimRight(loopbackBase, "/"),
		active:       map[string]int{},
		client:       &http.Client{Transport: tr},
	}
}

func (m *Manager) reload() *Manifest {
	st, err := os.Stat(m.path)
	if err == nil {
		m.mu.RLock()
		stale := m.man == nil || st.ModTime().After(m.modTime)
		m.mu.RUnlock()
		if stale {
			if man, err := LoadManifest(m.path); err == nil {
				m.mu.Lock()
				if m.man == nil || st.ModTime().After(m.modTime) {
					m.man = man
					m.modTime = st.ModTime()
				}
				m.mu.Unlock()
			}
		}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.man
}

func (m *Manager) activeIndex(key string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.active[key]
}

func (m *Manager) setActive(key string, idx int) {
	m.mu.Lock()
	m.active[key] = idx
	m.mu.Unlock()
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/live/")
	if rel == "seg" || rel == "res" {
		m.serveSegment(w, r, rel == "res")
		return
	}
	parts := strings.Split(rel, "/")
	if len(parts) == 2 && strings.HasSuffix(parts[1], ".m3u8") {
		tier := strings.TrimSuffix(parts[1], ".m3u8")
		m.servePlaylist(w, r, parts[0], tier)
		return
	}
	http.NotFound(w, r)
}

func (m *Manager) servePlaylist(w http.ResponseWriter, r *http.Request, slug, tier string) {
	man := m.reload()
	if man == nil {
		http.Error(w, "line manifest unavailable", http.StatusServiceUnavailable)
		return
	}
	ch := man.Channels[slug]
	if ch == nil || len(ch.Tiers[tier]) == 0 {
		http.NotFound(w, r)
		return
	}
	cands := ch.Tiers[tier]
	key := slug + "|" + tier
	active := m.activeIndex(key)
	var lastErr error
	for off := 0; off < len(cands); off++ {
		idx := (active + off) % len(cands)
		pl, err := m.fetchPlaylist(r.Context(), man, cands[idx], tier)
		if err != nil {
			lastErr = err
			continue
		}
		m.setActive(key, idx)
		base := man.PublicBase
		if base == "" {
			base = requestBase(r)
		}
		body := m.rewritePlaylist(pl, base, slug, tier, idx, man.Secret)
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, body)
		return
	}
	http.Error(w, "upstream unavailable: "+errString(lastErr), http.StatusBadGateway)
}

func (m *Manager) rewritePlaylist(pl *playlist, base, slug, tier string, ci int, secret string) string {
	var b strings.Builder
	lines := strings.Split(pl.text, "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" {
			b.WriteString("\n")
			continue
		}
		if strings.HasPrefix(line, "#") {
			if strings.Contains(line, `URI="`) {
				line = uriAttrRe.ReplaceAllStringFunc(line, func(match string) string {
					sub := uriAttrRe.FindStringSubmatch(match)
					if len(sub) < 2 {
						return match
					}
					abs := resolveURL(pl.mediaURL, sub[1])
					if abs == "" {
						return match
					}
					return `URI="` + proxyResourceURL(base, "res", slug, tier, ci, abs, secret) + `"`
				})
			}
			b.WriteString(line)
			b.WriteString("\n")
			continue
		}
		abs := resolveURL(pl.mediaURL, line)
		if abs == "" {
			continue
		}
		b.WriteString(proxyResourceURL(base, "seg", slug, tier, ci, abs, secret))
		b.WriteString("\n")
	}
	return b.String()
}

func proxyResourceURL(base, kind, slug, tier string, ci int, raw, secret string) string {
	enc := base64.RawURLEncoding.EncodeToString([]byte(raw))
	sig := resourceSignature(secret, kind, slug, tier, ci, raw)
	return fmt.Sprintf("%s/live/%s?k=%s&t=%s&c=%d&u=%s&s=%s", strings.TrimRight(base, "/"), kind, url.QueryEscape(slug), url.QueryEscape(tier), ci, enc, sig)
}

// resourceSignature binds proxy URLs to the current manifest so the public
// /live/ endpoint cannot be abused as an open SSRF proxy.
func resourceSignature(secret, kind, slug, tier string, ci int, raw string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%s|%s|%s|%d|%s", kind, slug, tier, ci, raw)
	return hex.EncodeToString(mac.Sum(nil))[:24]
}

func verifyResourceSignature(secret, kind, slug, tier string, ci int, raw, sig string) bool {
	if sig == "" {
		return false
	}
	want := resourceSignature(secret, kind, slug, tier, ci, raw)
	return hmac.Equal([]byte(sig), []byte(want))
}

func (m *Manager) serveSegment(w http.ResponseWriter, r *http.Request, asset bool) {
	q := r.URL.Query()
	slug, tier := q.Get("k"), q.Get("t")
	ci, _ := strconv.Atoi(q.Get("c"))
	kind := "seg"
	if asset {
		kind = "res"
	}
	rawBytes, err := base64.RawURLEncoding.DecodeString(q.Get("u"))
	if err != nil || len(rawBytes) == 0 {
		http.Error(w, "bad segment url", http.StatusBadRequest)
		return
	}
	rawURL := string(rawBytes)
	man := m.reload()
	if man == nil {
		http.Error(w, "line manifest unavailable", http.StatusServiceUnavailable)
		return
	}
	if !verifyResourceSignature(man.Secret, kind, slug, tier, ci, rawURL, q.Get("s")) {
		http.Error(w, "invalid resource signature", http.StatusForbidden)
		return
	}
	ch := man.Channels[slug]
	if ch == nil || len(ch.Tiers[tier]) == 0 {
		http.NotFound(w, r)
		return
	}
	cands := ch.Tiers[tier]
	if ci < 0 || ci >= len(cands) {
		ci = 0
	}
	// Try the exact URL first; this is the common path.
	if data, ctype, err := m.fetchBytes(r.Context(), man, rawURL, cands[ci].Headers, 25*time.Second); err == nil {
		writeBytes(w, data, ctype)
		return
	}
	if asset {
		http.Error(w, "upstream asset unavailable", http.StatusBadGateway)
		return
	}
	// Same-tier failover: refresh the current candidate playlist first (segment
	// URLs rotate on live streams), then walk the remaining same-tier backups.
	order := []int{ci}
	for off := 1; off < len(cands); off++ {
		order = append(order, (ci+off)%len(cands))
	}
	for _, idx := range order {
		pl, err := m.fetchPlaylist(r.Context(), man, cands[idx], tier)
		if err != nil {
			continue
		}
		seg := pickFreshSegment(pl.segments)
		if seg == "" {
			continue
		}
		data, ctype, err := m.fetchBytes(r.Context(), man, seg, cands[idx].Headers, 25*time.Second)
		if err != nil {
			continue
		}
		m.setActive(slug+"|"+tier, idx)
		writeBytes(w, data, ctype)
		return
	}
	http.Error(w, "upstream segment unavailable", http.StatusBadGateway)
}

func writeBytes(w http.ResponseWriter, data []byte, ctype string) {
	if ctype == "" {
		ctype = "video/mp2t"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func pickFreshSegment(segments []string) string {
	if len(segments) == 0 {
		return ""
	}
	// HLS only lists complete segments; the last entry is the freshest one
	// and is the best match for the slice the player was trying to fetch.
	return segments[len(segments)-1]
}

func requestBase(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if xf := r.Header.Get("X-Forwarded-Proto"); xf != "" {
		scheme = strings.TrimSpace(strings.Split(xf, ",")[0])
	}
	host := r.Host
	if host == "" {
		host = "127.0.0.1"
	}
	return scheme + "://" + host
}

func resolveURL(base *url.URL, raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	return u.String()
}

func (m *Manager) resolveUpstream(man *Manifest, raw string) string {
	raw = strings.TrimSpace(raw)
	if man != nil && man.PublicBase != "" && m.loopbackBase != "" {
		base := strings.TrimRight(man.PublicBase, "/")
		if raw == base || strings.HasPrefix(raw, base+"/") {
			return m.loopbackBase + strings.TrimPrefix(raw, base)
		}
	}
	return raw
}

func (m *Manager) doGet(ctx context.Context, man *Manifest, raw string, headers map[string]string) (*http.Response, error) {
	raw = m.resolveUpstream(man, raw)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		if k != "" && v != "" {
			req.Header.Set(k, v)
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "Mozilla/5.0")
	}
	return m.client.Do(req)
}

func (m *Manager) fetchPlaylist(ctx context.Context, man *Manifest, cand Candidate, tier string) (*playlist, error) {
	current := cand.URL
	for depth := 0; depth < 3; depth++ {
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		resp, err := m.doGet(cctx, man, current, cand.Headers)
		if err != nil {
			cancel()
			return nil, err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		finalURL := resp.Request.URL
		text := strings.TrimSpace(string(body))
		if strings.HasPrefix(text, "#EXT-X-STREAM-INF") || strings.Contains(text, "\n#EXT-X-STREAM-INF") {
			next, err := pickVariant(finalURL, text, tier)
			if err != nil {
				return nil, err
			}
			current = next
			continue
		}
		if !strings.Contains(text, "#EXTINF") {
			return nil, fmt.Errorf("不是有效 HLS 播放列表")
		}
		segs := parseSegments(text, finalURL)
		if len(segs) == 0 {
			return nil, fmt.Errorf("播放列表里没有分片")
		}
		return &playlist{mediaURL: finalURL, text: text, segments: segs}, nil
	}
	return nil, fmt.Errorf("主播放列表层级过深")
}

func parseSegments(text string, base *url.URL) []string {
	var segs []string
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if abs := resolveURL(base, line); abs != "" {
			segs = append(segs, abs)
		}
	}
	return segs
}

type variant struct {
	url  string
	area int
}

func pickVariant(base *url.URL, text, tier string) (string, error) {
	var vs []variant
	lines := strings.Split(text, "\n")
	var pendingArea = -1
	for _, raw := range lines {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF") {
			pendingArea = 0
			if idx := strings.Index(strings.ToUpper(line), "RESOLUTION="); idx >= 0 {
				rest := line[idx+len("RESOLUTION="):]
				if c := strings.IndexAny(rest, ", "); c >= 0 {
					rest = rest[:c]
				}
				parts := strings.SplitN(strings.ToLower(rest), "x", 2)
				if len(parts) == 2 {
					w, _ := strconv.Atoi(parts[0])
					h, _ := strconv.Atoi(parts[1])
					pendingArea = w * h
				}
			}
			continue
		}
		if pendingArea >= 0 && line != "" && !strings.HasPrefix(line, "#") {
			if abs := resolveURL(base, line); abs != "" {
				vs = append(vs, variant{url: abs, area: pendingArea})
			}
			pendingArea = -1
		}
	}
	if len(vs) == 0 {
		return "", fmt.Errorf("主播放列表里没有可用子列表")
	}
	best := vs[0]
	for _, v := range vs[1:] {
		switch tier {
		case "sd":
			if v.area < best.area {
				best = v
			}
		case "hd":
			bestArea, vArea := best.area, v.area
			if bestArea <= 0 {
				bestArea = 1 << 30
			}
			if vArea <= 0 {
				vArea = 1 << 30
			}
			// Prefer around 720p/1080p while avoiding the top UHD variant.
			if absInt(vArea-1280*720) < absInt(bestArea-1280*720) {
				best = v
			}
		default:
			if v.area > best.area {
				best = v
			}
		}
	}
	return best.url, nil
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (m *Manager) fetchBytes(ctx context.Context, man *Manifest, raw string, headers map[string]string, timeout time.Duration) ([]byte, string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := m.doGet(cctx, man, raw, headers)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("empty body")
	}
	return data, resp.Header.Get("Content-Type"), nil
}

func errString(err error) string {
	if err == nil {
		return "unknown error"
	}
	return err.Error()
}
