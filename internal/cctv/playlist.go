package cctv

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (g *Gateway) fetchMediaPlaylist(ctx context.Context, rawURL string, headers map[string]string, depth int) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	initOrigin := rawURL
	if depth == 0 {
		// headers are only valid for the origin that bkliveinfo handed out
		for k, v := range playlistRequestHeaders(rawURL, rawURL, headers) {
			setWireHeader(req, k, v)
		}
	} else {
		for k, v := range playlistRequestHeaders(rawURL, initOrigin, headers) {
			setWireHeader(req, k, v)
		}
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("播放列表 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return "", "", err
	}
	text := strings.TrimSpace(string(data))
	if !strings.Contains(text, "#EXTM3U") || !strings.Contains(text, "#EXTINF") {
		return "", "", fmt.Errorf("上游返回的不是 M3U 播放列表")
	}
	finalURL := resp.Request.URL.String()
	if strings.Contains(text, "#EXT-X-STREAM-INF") && depth < 2 {
		variant := pickBestVariant(finalURL, text)
		if variant == "" {
			return "", "", fmt.Errorf("主播放列表没有可用子列表")
		}
		nextHeaders := map[string]string(nil)
		if len(headers) > 0 && sameOriginStrings(rawURL, finalURL) && sameOriginStrings(finalURL, variant) {
			nextHeaders = headers
		}
		return g.fetchMediaPlaylist(ctx, variant, nextHeaders, depth+1)
	}
	return text, finalURL, nil
}

// playlistRequestHeaders mirrors legacy _bk_build_headers: qqlive UA + live
// referer + HLS accept list; signed UID is only kept on the original origin.
func playlistRequestHeaders(requestURL, originURL string, signed map[string]string) map[string]string {
	h := map[string]string{
		"User-Agent":      "qqlive",
		"Referer":         "https://live.cctv.cn/",
		"Accept":          "application/vnd.apple.mpegurl,application/json,*/*",
		"Connection":      "keep-alive",
		"Accept-Encoding": "identity",
	}
	if len(signed) == 0 {
		return h
	}
	if !sameOriginStrings(requestURL, originURL) {
		// legacy keeps only non-UID signed fields (in practice just User-Agent)
		for k, v := range signed {
			if strings.EqualFold(k, "UID") {
				continue
			}
			setHeaderFold(h, k, v)
		}
		return h
	}
	for k, v := range signed {
		if v != "" {
			setHeaderFold(h, k, v)
		}
	}
	return h
}

func setHeaderFold(h map[string]string, key, val string) {
	for k := range h {
		if strings.EqualFold(k, key) {
			delete(h, k)
		}
	}
	h[key] = val
}

// setWireHeader keeps the exact spelling of CCTV signed headers such as UID;
// http.Header.Set canonicalizes them to "Uid", which differs from legacy.
func setWireHeader(req *http.Request, key, val string) {
	for _, k := range []string{"UID", "APPID", "APPRANDOMSTR", "APPSIGN"} {
		if strings.EqualFold(key, k) {
			req.Header[k] = []string{val}
			return
		}
	}
	req.Header.Set(key, val)
}

func sameOriginStrings(a, b string) bool {
	ua, ea := url.Parse(a)
	ub, eb := url.Parse(b)
	if ea != nil || eb != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

var resolutionRe = regexp.MustCompile(`RESOLUTION=(\d+)x(\d+)`)

func pickBestVariant(baseURL, text string) string {
	type variant struct {
		url  string
		area int
		idx  int
	}
	var vs []variant
	lines := strings.Split(text, "\n")
	hasStream := false
	pendingArea := 0
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF") {
			hasStream = true
			pendingArea = 0
			if m := resolutionRe.FindStringSubmatch(line); m != nil {
				w, _ := strconv.Atoi(m[1])
				h, _ := strconv.Atoi(m[2])
				pendingArea = w * h
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if hasStream {
			abs := resolveURL(baseURL, line)
			if abs != "" {
				vs = append(vs, variant{url: abs, area: pendingArea, idx: i})
			}
			hasStream = false
		}
	}
	if len(vs) == 0 {
		return ""
	}
	sort.SliceStable(vs, func(i, j int) bool { return vs[i].area > vs[j].area })
	return vs[0].url
}

func resolveURL(baseURL, ref string) string {
	b, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	r, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return ""
	}
	out := b.ResolveReference(r)
	return out.String()
}

func (g *Gateway) rememberHeaders(base, raw string, headers map[string]string, playlistURLs []string) {
	baseOrigin := urlOrigin(base)
	var altOrigins []string
	seenOrigin := map[string]bool{baseOrigin: true}
	for _, pu := range playlistURLs {
		o := urlOrigin(pu)
		if o != "" && !seenOrigin[o] {
			seenOrigin[o] = true
			altOrigins = append(altOrigins, o)
		}
	}
	g.segMu.Lock()
	defer g.segMu.Unlock()
	if len(g.segHeaders) > 4096 {
		g.segHeaders = map[string]map[string]string{}
		g.segAlts = map[string][]string{}
		g.segNext = map[string]string{}
	}
	var segs []string
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		abs := resolveURL(base, s)
		if abs == "" {
			continue
		}
		segs = append(segs, abs)
		g.segHeaders[abs] = segmentRequestHeaders(base, abs, headers)
		if len(altOrigins) > 0 && urlOrigin(abs) == baseOrigin {
			u, err := url.Parse(abs)
			if err != nil {
				continue
			}
			var list []string
			for _, ao := range altOrigins {
				ap, err := url.Parse(ao)
				if err != nil {
					continue
				}
				au := *u
				au.Scheme, au.Host = ap.Scheme, ap.Host
				list = append(list, au.String())
			}
			g.segAlts[abs] = list
		}
	}
	for i := 0; i+1 < len(segs); i++ {
		g.segNext[segs[i]] = segs[i+1]
	}
}

// segmentRequestHeaders mirrors legacy _playback_request_headers: signed
// headers only on the playlist origin (or hosts that require them); otherwise
// only generic headers are sent, with Connection close for segment downloads.
func segmentRequestHeaders(baseURL, segURL string, signed map[string]string) map[string]string {
	keepSigned := sameOriginStrings(baseURL, segURL) || hostNeedsSignedHeaders(urlHostLower(segURL))
	h := map[string]string{
		"User-Agent":      "qqlive",
		"Accept":          "*/*",
		"Accept-Encoding": "identity",
		"Connection":      "close",
	}
	if keepSigned {
		h["Referer"] = "https://live.cctv.cn/"
		for k, v := range signed {
			if v != "" {
				setHeaderFold(h, k, v)
			}
		}
	}
	return h
}

func urlOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (g *Gateway) altsFor(realURL string) []string {
	g.segMu.Lock()
	defer g.segMu.Unlock()
	list := g.segAlts[realURL]
	if len(list) == 0 {
		return nil
	}
	out := make([]string, len(list))
	copy(out, list)
	return out
}

func (g *Gateway) headersFor(realURL string) map[string]string {
	g.segMu.Lock()
	h := g.segHeaders[realURL]
	g.segMu.Unlock()
	if h == nil {
		return g.mediaHeaders(nil)
	}
	cp := make(map[string]string, len(h))
	for k, v := range h {
		cp[k] = v
	}
	return cp
}

func (g *Gateway) rewritePlaylist(raw, base, proxyBase string) string {
	var b strings.Builder
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			b.WriteString(line)
			b.WriteByte('\n')
			continue
		}
		abs := resolveURL(base, s)
		if abs == "" || !IsValidMediaURL(abs) {
			b.WriteString(line)
			b.WriteByte('\n')
			continue
		}
		tok := base64.RawURLEncoding.EncodeToString([]byte(abs))
		b.WriteString(proxyBase)
		b.WriteString("/proxy.ts?=")
		b.WriteString(tok)
		b.WriteByte('\n')
	}
	return b.String()
}

func proxyToken(r *http.Request) string {
	raw := r.URL.RawQuery
	if idx := strings.Index(raw, "="); idx >= 0 {
		return raw[idx+1:]
	}
	if tok := r.URL.Query().Get("ts"); tok != "" {
		return tok
	}
	return ""
}

func hostOnly(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "未知线路"
	}
	return u.Hostname()
}

// verifyFirstSegment mirrors legacy _bk_validate_first_segment: reject a
// playlist whose CDN returns 403/HTML for the first segment (retry the last
// segment on 403), so callers can fail over to another bkliveinfo URL.
func (g *Gateway) verifyFirstSegment(ctx context.Context, raw, base string, headers map[string]string) error {
	var segs []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			segs = append(segs, resolveURL(base, line))
		}
	}
	if len(segs) == 0 {
		return fmt.Errorf("播放列表没有分片")
	}
	tryOne := func(segURL string) error {
		if segURL == "" || !IsValidMediaURL(segURL) {
			return fmt.Errorf("分片地址无效")
		}
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(pctx, http.MethodGet, segURL, nil)
		if err != nil {
			return err
		}
		for k, v := range segmentRequestHeaders(base, segURL, headers) {
			setWireHeader(req, k, v)
		}
		req.Header.Set("Range", "bytes=0-4095")
		resp, err := g.segClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 && resp.StatusCode != 206 {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
			return fmt.Errorf("返回 HTML")
		}
		n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if n < 188 {
			return fmt.Errorf("分片过小")
		}
		return nil
	}
	err := tryOne(segs[0])
	if err != nil && len(segs) >= 2 && strings.Contains(err.Error(), "403") {
		if e2 := tryOne(segs[len(segs)-1]); e2 == nil {
			return nil
		}
	}
	return err
}
