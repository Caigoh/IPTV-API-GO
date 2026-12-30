package cctv

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (g *Gateway) handleProxy(w http.ResponseWriter, r *http.Request) {
	tok := proxyToken(r)
	if tok == "" {
		http.Error(w, "missing proxy ts token", 400)
		return
	}
	dec, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		dec, err = base64.URLEncoding.DecodeString(tok)
	}
	if err != nil {
		http.Error(w, "invalid proxy token", 400)
		return
	}
	realURL := string(dec)
	if !IsValidMediaURL(realURL) {
		http.Error(w, "forbidden proxy url", 403)
		return
	}
	rangeHdr := r.Header.Get("Range")
	if item, ok := g.cache.get(realURL); ok && item != nil {
		serveCached(w, r, item, rangeHdr)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	hdrs := g.headersFor(realURL)
	alts := g.altsFor(realURL)
	targets := []proxyTarget{{url: realURL, headers: hdrs}}
	for _, alt := range alts {
		targets = append(targets, proxyTarget{url: alt, headers: hdrs}, proxyTarget{url: alt})
		if len(targets) >= 4 {
			break
		}
	}
	targets = append(targets, proxyTarget{url: realURL, headers: hdrs})
	if len(targets) > 6 {
		targets = targets[:6]
	}
	var resp *http.Response
	var lastErr error
	for attempt, t := range targets {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				lastErr = ctx.Err()
				break
			case <-time.After(time.Duration(attempt) * 100 * time.Millisecond):
			}
			if ctx.Err() != nil {
				break
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.url, nil)
		if err != nil {
			lastErr = err
			continue
		}
		th := t.headers
		if th == nil {
			th = g.mediaHeaders(nil)
		}
		for k, v := range th {
			setWireHeader(req, k, v)
		}
		if rangeHdr != "" {
			req.Header.Set("Range", rangeHdr)
		}
		rresp, err := g.segClient.Do(req)
		if err != nil {
			lastErr = err
			g.markHostBad(hostOnly(t.url))
			g.logf("代理分片 %s 失败: %v", hostOnly(t.url), err)
			continue
		}
		if rresp.StatusCode != 200 && rresp.StatusCode != 206 {
			lastErr = fmt.Errorf("HTTP %d", rresp.StatusCode)
			if rresp.StatusCode == 403 || rresp.StatusCode == 429 || rresp.StatusCode >= 500 {
				g.markHostBad(hostOnly(t.url))
			}
			g.logf("代理分片 %s 返回 HTTP %d", hostOnly(t.url), rresp.StatusCode)
			_, _ = io.Copy(io.Discard, io.LimitReader(rresp.Body, 2048))
			rresp.Body.Close()
			continue
		}
		if strings.HasPrefix(strings.ToLower(rresp.Header.Get("Content-Type")), "text/html") {
			lastErr = fmt.Errorf("返回 HTML")
			rresp.Body.Close()
			continue
		}
		resp = rresp
		break
	}
	if resp == nil {
		if lastErr == nil {
			lastErr = fmt.Errorf("没有可用线路")
		}
		http.Error(w, "upstream unavailable: "+lastErr.Error(), 502)
		return
	}
	defer resp.Body.Close()
	if rangeHdr != "" || resp.StatusCode == 206 {
		copyProxyHeaders(w.Header(), resp.Header)
		w.Header().Set("X-Cache", "MISS")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 32<<20))
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil && len(data) == 0 {
		http.Error(w, "read upstream failed", 502)
		return
	}
	g.cache.put(realURL, data, resp.Header)
	copyProxyHeaders(w.Header(), resp.Header)
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "video/mp2t")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-Cache", "MISS")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(200)
	_, _ = w.Write(data)
}

func copyProxyHeaders(dst, src http.Header) {
	for _, k := range []string{"Content-Type", "Content-Range", "Accept-Ranges", "Content-Length"} {
		if v := src.Get(k); v != "" {
			dst.Set(k, v)
		}
	}
}

func serveCached(w http.ResponseWriter, r *http.Request, item *segItem, rangeHdr string) {
	data := item.data
	w.Header().Set("Content-Type", item.headers.Get("Content-Type"))
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "video/mp2t")
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("X-Cache", "HIT-RAM")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=300")
	if rangeHdr != "" && strings.HasPrefix(rangeHdr, "bytes=") {
		parts := strings.SplitN(strings.TrimPrefix(rangeHdr, "bytes="), "-", 2)
		start, _ := strconv.Atoi(parts[0])
		end := len(data) - 1
		if len(parts) == 2 && parts[1] != "" {
			if n, err := strconv.Atoi(parts[1]); err == nil && n < end {
				end = n
			}
		}
		if start < 0 || start > end || start >= len(data) {
			http.Error(w, "range not satisfiable", 416)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(206)
		if r.Method != http.MethodHead {
			_, _ = w.Write(data[start : end+1])
		}
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

type proxyTarget struct {
	url     string
	headers map[string]string
}
