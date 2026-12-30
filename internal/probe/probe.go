// Package probe validates IPTV candidates: playlist parsing, first-segment
// download speed and HLS resolution detection (pure Go).
package probe

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
)

type Options struct {
	UserAgent string
	FilterAd  bool
	Timeout   time.Duration
	Client    *http.Client
}

type Result struct {
	OK          bool
	Speed       float64 // MiB/s
	Width       int
	Height      int
	Resolution  string
	BitrateKbps int
	Codec       string
	LatencyMs   int
	Err         string
}

var (
	resRe       = regexp.MustCompile(`(?i)RESOLUTION=(\d+)x(\d+)`)
	bandwidthRe = regexp.MustCompile(`(?i)BANDWIDTH=(\d+)`)
	codecsRe    = regexp.MustCompile(`(?i)CODECS="([^"]+)"`)
	adPathRe    = regexp.MustCompile(`(?i)(/ad/|/ads/|advert|guanggao|/gg/|promo)`)
	cleanLineRe = regexp.MustCompile(`\s+`)
)

// Test checks a URL and returns its speed and, when available, resolution.
func Test(ctx context.Context, rawURL string, headers map[string]string, opt Options) Result {
	if opt.Timeout <= 0 {
		opt.Timeout = 8 * time.Second
	}
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, opt.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Result{Err: "URL 无效: " + err.Error()}
	}
	applyHeaders(req, headers, opt.UserAgent)
	resp, err := opt.Client.Do(req)
	if err != nil {
		return Result{Err: clipErr(err), LatencyMs: int(time.Since(start).Milliseconds())}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return Result{Err: fmt.Sprintf("HTTP %d", resp.StatusCode), LatencyMs: int(time.Since(start).Milliseconds())}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil && len(body) == 0 {
		return Result{Err: "读取播放列表失败: " + clipErr(err), LatencyMs: int(time.Since(start).Milliseconds())}
	}
	text := strings.TrimSpace(string(body))
	if !strings.HasPrefix(text, "#EXTM3U") && !strings.Contains(text, "#EXTINF") {
		// Direct stream (TS/FLV/etc.) — body sample itself measures speed.
		elapsed := time.Since(start).Seconds()
		if elapsed < 0.05 {
			elapsed = 0.05
		}
		bytes := len(body)
		if bytes < 1024 {
			return Result{Err: "响应内容为空或过小", LatencyMs: int(time.Since(start).Milliseconds())}
		}
		speed := float64(bytes) / elapsed / 1024 / 1024
		return Result{OK: true, Speed: round2(speed), LatencyMs: int(time.Since(start).Milliseconds())}
	}
	base := resp.Request.URL
	mediaURL, mediaText, w, h, isMaster, err := pickPlaylist(base, text)
	if err != nil {
		return Result{Err: err.Error(), LatencyMs: int(time.Since(start).Milliseconds())}
	}
	if isMaster {
		// Fetch the selected variant playlist and extract its first segment.
		vctx, vcancel := context.WithTimeout(ctx, opt.Timeout)
		vreq, verr := http.NewRequestWithContext(vctx, http.MethodGet, mediaURL, nil)
		if verr == nil {
			applyHeaders(vreq, headers, opt.UserAgent)
		}
		var vresp *http.Response
		if verr == nil {
			vresp, verr = opt.Client.Do(vreq)
		}
		if verr != nil || vresp == nil || vresp.StatusCode != http.StatusOK {
			if vresp != nil {
				vresp.Body.Close()
			}
			vcancel()
			return Result{Err: "子播放列表读取失败", LatencyMs: int(time.Since(start).Milliseconds())}
		}
		vbody, _ := io.ReadAll(io.LimitReader(vresp.Body, 512<<10))
		vbase := vresp.Request.URL
		vresp.Body.Close()
		vcancel()
		mediaText = string(vbody)
		variantURL, _, _, _, _, verr := pickPlaylist(vbase, mediaText)
		if verr != nil {
			return Result{Err: "子播放列表无分片: " + verr.Error(), LatencyMs: int(time.Since(start).Milliseconds())}
		}
		mediaURL = variantURL
	}
	if opt.FilterAd && looksLikeAd(text, mediaText) {
		return Result{Err: "疑似广告/单片播放列表", LatencyMs: int(time.Since(start).Milliseconds())}
	}
	segCtx, cancelSeg := context.WithTimeout(ctx, opt.Timeout)
	defer cancelSeg()
	segReq, err := http.NewRequestWithContext(segCtx, http.MethodGet, mediaURL, nil)
	if err != nil {
		return Result{Err: "分片 URL 无效", LatencyMs: int(time.Since(start).Milliseconds())}
	}
	applyHeaders(segReq, headers, opt.UserAgent)
	segReq.Header.Set("Range", "bytes=0-1048575")
	segStart := time.Now()
	segResp, err := opt.Client.Do(segReq)
	if err != nil {
		return Result{Err: "分片请求失败: " + clipErr(err), LatencyMs: int(time.Since(start).Milliseconds())}
	}
	defer segResp.Body.Close()
	if segResp.StatusCode != http.StatusOK && segResp.StatusCode != http.StatusPartialContent {
		return Result{Err: fmt.Sprintf("分片 HTTP %d", segResp.StatusCode), LatencyMs: int(time.Since(start).Milliseconds())}
	}
	n, readErr := io.Copy(io.Discard, io.LimitReader(segResp.Body, 1<<20))
	elapsed := time.Since(segStart).Seconds()
	if elapsed < 0.05 {
		elapsed = 0.05
	}
	if n == 0 && readErr != nil {
		return Result{Err: "分片读取失败: " + clipErr(readErr), LatencyMs: int(time.Since(start).Milliseconds())}
	}
	if n < 1024 {
		return Result{Err: "分片内容过小", LatencyMs: int(time.Since(start).Milliseconds())}
	}
	speed := float64(n) / elapsed / 1024 / 1024
	bw, codec := parseMasterMeta(text)
	res := Result{OK: true, Speed: round2(speed), Width: w, Height: h, BitrateKbps: bw, Codec: codec, LatencyMs: int(time.Since(start).Milliseconds())}
	if w > 0 && h > 0 {
		res.Resolution = fmt.Sprintf("%dx%d", w, h)
	}
	return res
}

func applyHeaders(req *http.Request, headers map[string]string, ua string) {
	if req.Header.Get("User-Agent") == "" {
		if headers != nil && headers["User-Agent"] != "" {
			req.Header.Set("User-Agent", headers["User-Agent"])
		} else if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
	}
	if headers != nil && headers["Referer"] != "" {
		req.Header.Set("Referer", headers["Referer"])
	}
}

func pickPlaylist(base *url.URL, text string) (mediaURL, mediaText string, w, h int, isMaster bool, err error) {
	lines := scanLines(text)
	// Master playlist: choose highest RESOLUTION variant.
	bestIdx, firstIdx, bw, bh := -1, -1, 0, 0
	for i, line := range lines {
		if !strings.HasPrefix(line, "#EXT-X-STREAM-INF") {
			continue
		}
		if firstIdx < 0 {
			firstIdx = i
		}
		m := resRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ww, _ := strconv.Atoi(m[1])
		hh, _ := strconv.Atoi(m[2])
		if bestIdx < 0 || ww*hh > bw*bh {
			bestIdx, bw, bh = i, ww, hh
		}
	}
	if bestIdx < 0 && firstIdx >= 0 {
		bestIdx = firstIdx
	}
	start := 0
	if bestIdx >= 0 {
		w, h = bw, bh
		isMaster = true
		start = bestIdx + 1
	}
	seg := ""
	for i := start; i < len(lines); i++ {
		line := lines[i]
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		seg = line
		break
	}
	if seg == "" {
		return "", "", 0, 0, false, fmt.Errorf("播放列表里没有可用的分片地址")
	}
	ref, err := url.Parse(strings.TrimSpace(seg))
	if err != nil {
		return "", "", 0, 0, false, fmt.Errorf("分片地址无效")
	}
	abs := base.ResolveReference(ref).String()
	return abs, text, w, h, isMaster, nil
}

func scanLines(text string) []string {
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	var out []string
	for sc.Scan() {
		out = append(out, strings.TrimSpace(sc.Text()))
	}
	return out
}

func looksLikeAd(masterText, mediaText string) bool {
	lines := scanLines(mediaText)
	if len(lines) == 0 {
		lines = scanLines(masterText)
	}
	segs := 0
	hasEnd := false
	for _, line := range lines {
		if line == "" || strings.HasPrefix(line, "#") {
			if line == "#EXT-X-ENDLIST" {
				hasEnd = true
			}
			continue
		}
		segs++
		if adPathRe.MatchString(line) {
			return true
		}
	}
	return hasEnd && segs <= 1
}

func clipErr(err error) string {
	if err == nil {
		return ""
	}
	msg := cleanLineRe.ReplaceAllString(err.Error(), " ")
	if len(msg) > 160 {
		msg = msg[:160]
	}
	return msg
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

// SpeedThreshold resolves the minimum speed for a detected resolution.
func SpeedThreshold(cfg *config.Config, w, h int) float64 {
	base := cfg.Float("min_speed")
	if !cfg.Bool("open_filter_speed") {
		return 0
	}
	m := cfg.Get("resolution_speed_map")
	bestW, bestH := 0, 0
	for _, item := range strings.Split(m, ",") {
		parts := strings.Split(strings.TrimSpace(item), ":")
		if len(parts) != 2 {
			continue
		}
		rw, rh, ok := config.ParseResolution(parts[0])
		if !ok {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		if err != nil {
			continue
		}
		if w > 0 && h > 0 && rw <= w && rh <= h && rw*rh >= bestW*bestH {
			bestW, bestH, base = rw, rh, v
		}
	}
	return base
}

func parseMasterMeta(text string) (bitrateKbps int, codec string) {
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#EXT-X-STREAM-INF") {
			continue
		}
		if m := bandwidthRe.FindStringSubmatch(line); m != nil {
			if v, err := strconv.Atoi(m[1]); err == nil && v/1000 > bitrateKbps {
				bitrateKbps = v / 1000
			}
		}
		if m := codecsRe.FindStringSubmatch(line); m != nil && codec == "" {
			parts := strings.Split(m[1], ",")
			if len(parts) > 0 {
				codec = strings.TrimSpace(parts[0])
			}
		}
	}
	return bitrateKbps, codec
}
