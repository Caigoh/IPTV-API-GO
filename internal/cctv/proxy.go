package cctv

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	maxProxySegmentBytes = 20 << 20
	maxSegmentAttempts   = 32
)

type proxyTarget struct {
	url     string
	headers map[string]string
}

func (g *Gateway) targetsFor(realURL string) []proxyTarget {
	hdrs := g.headersFor(realURL)
	type rawTarget struct {
		url     string
		headers map[string]string
	}
	targets := []rawTarget{{url: realURL, headers: hdrs}}
	seen := map[string]bool{realURL: true}
	for _, alt := range g.altsFor(realURL) {
		if alt == "" || seen[alt] {
			continue
		}
		seen[alt] = true
		targets = append(targets, rawTarget{url: alt, headers: g.headersFor(alt)})
		if len(targets) >= 8 {
			break
		}
	}
	out := make([]proxyTarget, 0, len(targets))
	for _, t := range targets {
		out = append(out, proxyTarget{url: t.url, headers: t.headers})
	}
	return out
}

func parseRangeHeader(h string) (start, end int64, ok bool) {
	h = strings.TrimSpace(h)
	if h == "" || !strings.HasPrefix(strings.ToLower(h), "bytes=") {
		return 0, -1, false
	}
	spec := strings.TrimSpace(h[len("bytes="):])
	if spec == "" || strings.Contains(spec, ",") {
		return 0, -1, false
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
		return 0, -1, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil || start < 0 {
		return 0, -1, false
	}
	end = -1
	if s := strings.TrimSpace(parts[1]); s != "" {
		end, err = strconv.ParseInt(s, 10, 64)
		if err != nil || end < start {
			return 0, -1, false
		}
	}
	return start, end, true
}

func parseContentRange(v string) (start, end, total int64, ok bool) {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(strings.ToLower(v), "bytes ") {
		return 0, 0, 0, false
	}
	rest := strings.TrimSpace(v[len("bytes "):])
	slash := strings.Index(rest, "/")
	if slash < 0 {
		return 0, 0, 0, false
	}
	rng, tot := strings.TrimSpace(rest[:slash]), strings.TrimSpace(rest[slash+1:])
	dash := strings.Index(rng, "-")
	if dash < 0 {
		return 0, 0, 0, false
	}
	s, err1 := strconv.ParseInt(strings.TrimSpace(rng[:dash]), 10, 64)
	e, err2 := strconv.ParseInt(strings.TrimSpace(rng[dash+1:]), 10, 64)
	if err1 != nil || err2 != nil || s < 0 || e < s {
		return 0, 0, 0, false
	}
	total = -1
	if tot != "*" {
		t, err := strconv.ParseInt(tot, 10, 64)
		if err != nil || t <= 0 {
			return 0, 0, 0, false
		}
		total = t
	}
	return s, e, total, true
}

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
	rangeHdr := strings.TrimSpace(r.Header.Get("Range"))
	start := int64(0)
	end := int64(-1)
	if rangeHdr != "" {
		var ok bool
		start, end, ok = parseRangeHeader(rangeHdr)
		if !ok {
			http.Error(w, "range not supported", 416)
			return
		}
	}
	if item, ok := g.cache.get(realURL); ok && item != nil {
		serveCached(w, r, item, rangeHdr)
		g.prefetchNext(realURL)
		return
	}
	// If a background prefetch for this segment is already running, wait for
	// it so one upstream download serves both the prefetcher and the player.
	// A duplicate download doubled CDN load and was a frequent source of live
	// stutter on high-bitrate segments; fall back to a fresh request only if the
	// prefetch takes too long or fails.
	if ch, ok := g.prefetchChan(realURL); ok {
		select {
		case <-ch:
		case <-r.Context().Done():
			return
		case <-time.After(4 * time.Second):
		}
		if item, ok := g.cache.get(realURL); ok && item != nil {
			serveCached(w, r, item, rangeHdr)
			g.prefetchNext(realURL)
			return
		}
	}
	cacheable := rangeHdr == ""
	targets := g.targetsFor(realURL)
	if len(targets) == 0 {
		http.Error(w, "upstream unavailable", 502)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	offset := start
	total := int64(-1)
	headersWritten := false
	var buf bytes.Buffer
	if cacheable {
		buf.Grow(1 << 20)
	}
	var flusher http.Flusher
	if f, ok := w.(http.Flusher); ok {
		flusher = f
	}
	contentType := ""
	lastErr := fmt.Errorf("没有可用线路")
	done := false
	clientGone := false

	writeHeaders := func() {
		if headersWritten {
			return
		}
		ct := contentType
		if ct == "" {
			ct = "video/mp2t"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("X-Cache", "MISS")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age=300")
		if rangeHdr == "" {
			if total >= 0 {
				w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
			}
			w.WriteHeader(http.StatusOK)
		} else {
			if end < 0 || (total >= 0 && end >= total) {
				end = total - 1
			}
			length := end - start + 1
			if length < 0 {
				length = 0
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
			w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
			w.WriteHeader(http.StatusPartialContent)
		}
		headersWritten = true
	}

	for attempt := 0; attempt < maxSegmentAttempts && !done && !clientGone; attempt++ {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				lastErr = ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
			if ctx.Err() != nil {
				break
			}
		}
		t := targets[attempt%len(targets)]
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, t.url, nil)
		if e != nil {
			lastErr = e
			continue
		}
		for k, v := range t.headers {
			setWireHeader(req, k, v)
		}
		if rangeHdr != "" || offset > 0 {
			if end >= 0 {
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, end))
			} else {
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
			}
		}
		resp, e := g.segClient.Do(req)
		if e != nil {
			lastErr = e
			g.markHostBad(hostOnly(t.url))
			continue
		}
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			resp.Body.Close()
			if !headersWritten {
				http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
				return
			}
			break
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if resp.StatusCode == 403 || resp.StatusCode == 429 || resp.StatusCode >= 500 {
				g.markHostBad(hostOnly(t.url))
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
			resp.Body.Close()
			continue
		}
		if ct := strings.ToLower(resp.Header.Get("Content-Type")); strings.HasPrefix(ct, "text/html") {
			lastErr = fmt.Errorf("返回 HTML")
			resp.Body.Close()
			continue
		}
		srvStart := int64(0)
		if resp.StatusCode == http.StatusPartialContent {
			s, _, tot, ok := parseContentRange(resp.Header.Get("Content-Range"))
			if !ok {
				lastErr = fmt.Errorf("Content-Range 无效")
				resp.Body.Close()
				continue
			}
			srvStart = s
			if tot > 0 {
				total = tot
			}
			if srvStart > offset {
				lastErr = fmt.Errorf("服务端返回的分片起点异常")
				resp.Body.Close()
				continue
			}
		} else if resp.ContentLength > 0 {
			total = resp.ContentLength
		}
		if contentType == "" {
			contentType = resp.Header.Get("Content-Type")
		}
		if total >= 0 {
			if start >= total {
				resp.Body.Close()
				if !headersWritten {
					http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
					return
				}
				break
			}
			if end < 0 || end >= total {
				end = total - 1
			}
		}
		// An upstream server that ignores Range returns 200 from byte 0; skip
		// the already-delivered prefix instead of restarting the response.
		skip := offset - srvStart
		if resp.StatusCode == http.StatusOK {
			skip = offset
		}
		chunk := make([]byte, 64<<10)
		for !done && !clientGone {
			n, rerr := resp.Body.Read(chunk)
			if n > 0 {
				b := chunk[:n]
				if skip > 0 {
					if int64(len(b)) <= skip {
						skip -= int64(len(b))
						b = nil
					} else {
						b = b[skip:]
						skip = 0
					}
				}
				if len(b) > 0 && end >= 0 && offset+int64(len(b)) > end+1 {
					b = b[:end+1-offset]
				}
				if len(b) > 0 {
					writeHeaders()
					if cacheable {
						buf.Write(b)
					}
					if _, werr := w.Write(b); werr != nil {
						clientGone = true
						break
					}
					if flusher != nil {
						flusher.Flush()
					}
					offset += int64(len(b))
				}
			}
			if end >= 0 && offset > end {
				done = true
				break
			}
			if rerr != nil {
				if rerr == io.EOF && end < 0 {
					total = offset
					done = true
				}
				break
			}
		}
		resp.Body.Close()
		if !done && !clientGone {
			lastErr = fmt.Errorf("上游分片在 %d 字节处中断", offset)
		}
	}
	if clientGone {
		return
	}
	if !headersWritten {
		msg := "upstream unavailable"
		if lastErr != nil {
			msg += ": " + lastErr.Error()
		}
		http.Error(w, msg, http.StatusBadGateway)
		return
	}
	if cacheable && done && total > 0 && int64(buf.Len()) == total {
		g.cache.put(realURL, buf.Bytes(), http.Header{"Content-Type": []string{contentType}})
		g.prefetchNext(realURL)
	}
}

// prefetchNext downloads the following segment into the RAM cache after a
// segment is served, so the next player request is answered without waiting
// for the upstream CDN. Like the player proxy, it resumes truncated upstream
// responses with Range requests.
func (g *Gateway) prefetchNext(realURL string) {
	if g.cache.maxBytes <= 0 {
		return
	}
	g.segMu.Lock()
	next := g.segNext[realURL]
	if next == "" || g.cache.has(next) {
		g.segMu.Unlock()
		return
	}
	if _, busy := g.prefetching[next]; busy {
		g.segMu.Unlock()
		return
	}
	ch := make(chan struct{})
	g.prefetching[next] = ch
	g.segMu.Unlock()
	go func() {
		defer func() {
			g.segMu.Lock()
			delete(g.prefetching, next)
			close(ch)
			g.segMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, ct, err := g.downloadSegment(ctx, next)
		if err == nil && len(data) >= 188 {
			h := http.Header{}
			h.Set("Content-Type", ct)
			g.cache.put(next, data, h)
		}
	}()
}

func (g *Gateway) prefetchChan(realURL string) (chan struct{}, bool) {
	g.segMu.Lock()
	defer g.segMu.Unlock()
	ch, ok := g.prefetching[realURL]
	return ch, ok
}

func (g *Gateway) downloadSegment(ctx context.Context, realURL string) ([]byte, string, error) {
	targets := g.targetsFor(realURL)
	if len(targets) == 0 {
		return nil, "", fmt.Errorf("没有可用线路")
	}
	var buf bytes.Buffer
	offset := int64(0)
	total := int64(-1)
	contentType := ""
	lastErr := fmt.Errorf("没有可用线路")
	for attempt := 0; attempt < maxSegmentAttempts; attempt++ {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, "", ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
		t := targets[attempt%len(targets)]
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.url, nil)
		if err != nil {
			lastErr = err
			continue
		}
		for k, v := range t.headers {
			setWireHeader(req, k, v)
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := g.segClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
			resp.Body.Close()
			continue
		}
		if ct := strings.ToLower(resp.Header.Get("Content-Type")); strings.HasPrefix(ct, "text/html") {
			lastErr = fmt.Errorf("返回 HTML")
			resp.Body.Close()
			continue
		}
		srvStart := int64(0)
		if resp.StatusCode == http.StatusPartialContent {
			s, _, tot, ok := parseContentRange(resp.Header.Get("Content-Range"))
			if !ok || s > offset {
				resp.Body.Close()
				lastErr = fmt.Errorf("Content-Range 异常")
				continue
			}
			srvStart = s
			if tot > 0 {
				total = tot
			}
		} else if resp.ContentLength > 0 {
			total = resp.ContentLength
		}
		if contentType == "" {
			contentType = resp.Header.Get("Content-Type")
		}
		if total > maxProxySegmentBytes {
			resp.Body.Close()
			return nil, "", fmt.Errorf("分片过大: %d", total)
		}
		skip := offset - srvStart
		if resp.StatusCode == http.StatusOK {
			skip = offset
		}
		chunk := make([]byte, 64<<10)
		complete := false
		for {
			n, rerr := resp.Body.Read(chunk)
			if n > 0 {
				b := chunk[:n]
				if skip > 0 {
					if int64(len(b)) <= skip {
						skip -= int64(len(b))
						b = nil
					} else {
						b = b[skip:]
						skip = 0
					}
				}
				if len(b) > 0 {
					if int64(buf.Len()) >= maxProxySegmentBytes {
						resp.Body.Close()
						return nil, "", fmt.Errorf("分片过大")
					}
					buf.Write(b)
					offset += int64(len(b))
				}
			}
			if rerr != nil {
				if rerr == io.EOF && (total <= 0 || offset >= total) {
					complete = true
				}
				break
			}
		}
		resp.Body.Close()
		if complete {
			if contentType == "" {
				contentType = "video/mp2t"
			}
			return buf.Bytes(), contentType, nil
		}
		lastErr = fmt.Errorf("上游分片在 %d 字节处中断", offset)
	}
	return nil, "", lastErr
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
	if rangeHdr != "" {
		start, end, ok := parseRangeHeader(rangeHdr)
		if !ok {
			http.Error(w, "range not supported", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if end < 0 || end >= int64(len(data)) {
			end = int64(len(data)) - 1
		}
		if start >= int64(len(data)) || start > end {
			http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)
		if r.Method != http.MethodHead {
			_, _ = w.Write(data[start : end+1])
		}
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
