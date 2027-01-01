package cctv

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/model"
)

// Service embeds the native CCTV gateway in the main HTTP server under /ysp/
// and exposes panel-friendly status/check/diag helpers.
type Service struct {
	port int
	gw   *Gateway

	logf func(string, ...any)

	mu        sync.Mutex
	alive     bool
	lastErr   string
	startedAt float64
}

// NewService builds an embedded CCTV gateway service. It does not listen on a
// separate port; the main panel mux mounts Handler() at /ysp/.
func NewService(port int, publicURL, epgURL string, cacheMB int, logf func(string, ...any)) *Service {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	gw := NewGateway(port, publicURL, epgURL, cacheMB)
	gw.SetMountPath("/ysp")
	return &Service{port: port, gw: gw, logf: logf}
}

// Start marks the embedded gateway as ready.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	s.alive = true
	s.lastErr = ""
	s.startedAt = float64(time.Now().Unix())
	s.mu.Unlock()
	s.logf("央视频 Go 网关已挂载: /ysp（与主服务共用端口）")
	s.gw.WarmDevice()
	go func() {
		<-ctx.Done()
		_ = s.Close()
	}()
	return nil
}

// Close marks the embedded gateway as stopped.
func (s *Service) Close() error {
	s.mu.Lock()
	s.alive = false
	s.mu.Unlock()
	return nil
}

// Handler returns the gateway HTTP handler (mount with /ysp prefix stripped).
func (s *Service) Handler() http.Handler { return s.gw }

// SetPublicURL overrides the public base URL advertised by the gateway.
func (s *Service) SetPublicURL(u string) {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	if u != "" && !strings.HasSuffix(u, "/ysp") {
		u += "/ysp"
	}
	s.gw.publicURL = u
}

// SetMountPath sets the public path prefix (default /ysp).
func (s *Service) SetMountPath(prefix string) { s.gw.SetMountPath(prefix) }

// SetDeviceStatePath sets the persistent high-bitrate device identity file.
func (s *Service) SetDeviceStatePath(path string) { s.gw.SetDeviceStatePath(path) }

// Snapshot reports the in-process gateway for the panel process list.
func (s *Service) Snapshot() *model.RuntimeProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &model.RuntimeProcess{PID: os.Getpid(), Alive: s.alive, StartedAt: s.startedAt}
}

// Base returns the logical base address of the embedded gateway.
func (s *Service) Base() string { return s.PublicBase() }

// PublicBase returns the address advertised to players.
func (s *Service) PublicBase() string {
	if s.gw.publicURL != "" {
		return s.gw.publicURL
	}
	return "http://127.0.0.1" + s.gw.MountPath()
}

// Overview builds the payload consumed by the panel 央视频 tab.
func (s *Service) Overview() map[string]any {
	s.mu.Lock()
	alive := s.alive
	lastErr := s.lastErr
	s.mu.Unlock()
	now := time.Now()
	health := s.gw.healthData()
	if !alive && lastErr != "" {
		health["ok"] = false
	}
	health["mode"] = "go-native"

	channels := make([]map[string]any, 0, len(Catalog))
	for _, ch := range Catalog {
		st := s.gw.states[ch.Slug]
		st.mu.Lock()
		mode, lastOK, lastErrCh := st.mode, st.lastOK, st.lastErr
		st.mu.Unlock()
		if mode == "" || mode == "idle" {
			mode = "idle"
		}
		refresh := "从未拉取"
		if !lastOK.IsZero() {
			refresh = fmt.Sprintf("%d 秒前", int(now.Sub(lastOK).Seconds()))
		}
		status := "ok"
		if lastErrCh != "" {
			status = "error"
		} else if lastOK.IsZero() {
			status = "idle"
		}
		channels = append(channels, map[string]any{
			"slug":         ch.Slug,
			"name":         ch.Name,
			"group":        ch.Group,
			"mode":         mode,
			"last_refresh": refresh,
			"status":       status,
			"error":        lastErrCh,
			"playlist_url": s.PublicBase() + "/" + ch.Slug + ".m3u8",
		})
	}

	count, sizeMB, hitRate, _, _ := s.gw.cache.Stats()
	summary := []string{
		fmt.Sprintf("Go 原生网关 v%s", gatewayVersion),
		fmt.Sprintf("运行 %d 秒", int(now.Sub(s.gw.started).Seconds())),
		fmt.Sprintf("分片缓存 %.1fMB · 命中率 %.1f%% · 条目 %d", sizeMB, hitRate, count),
		"1080p bkliveinfo · 统一路径 /ysp",
	}
	events := s.gw.recentLogs()
	if events == nil {
		events = []string{}
	}
	errText := lastErr
	if !alive && errText == "" {
		errText = "网关未启动"
	}
	base := s.PublicBase()
	payload := map[string]any{
		"ok":          true,
		"reachable":   alive,
		"base":        base,
		"public_base": base,
		"path":        s.gw.MountPath(),
		"updated_at":  float64(now.Unix()),
		"health_ms":   0.1,
		"diag_ms":     0.1,
		"health":      health,
		"endpoints": map[string]string{
			"root":     base + "/",
			"all_m3u":  base + "/all.m3u",
			"playlist": base + "/<slug>.m3u8",
			"health":   base + "/health",
			"diag":     base + "/diag",
			"proxy":    base + "/proxy.ts",
		},
		"diag": map[string]any{
			"summary":  summary,
			"channels": channels,
			"events":   events,
		},
	}
	if errText != "" {
		payload["error"] = errText
	}
	return payload
}

// DiagRaw returns the plain-text diagnostic report.
func (s *Service) DiagRaw() map[string]any {
	return map[string]any{"ok": true, "status": 200, "content": s.gw.diagText(), "error": ""}
}

// Check probes one channel playlist and its first segment fully in-process.
func (s *Service) Check(slug string) (map[string]any, bool) {
	slug = strings.TrimSpace(strings.ToLower(slug))
	if FindChannel(slug) == nil {
		return map[string]any{"ok": false, "slug": slug, "error": "未知频道"}, false
	}
	s.mu.Lock()
	alive := s.alive
	s.mu.Unlock()
	if !alive {
		return map[string]any{"ok": false, "slug": slug, "error": "网关未启动"}, true
	}
	start := time.Now()
	playlistReq := httptest.NewRequest(http.MethodGet, "http://gateway/"+slug+".m3u8?tier=1080", nil)
	playlistReq.Host = "gateway"
	rec := httptest.NewRecorder()
	s.gw.ServeHTTP(rec, playlistReq)
	playlistMS := float64(time.Since(start).Microseconds()) / 1000
	if rec.Code != 200 {
		msg := strings.TrimSpace(rec.Body.String())
		if len(msg) > 160 {
			msg = msg[:160]
		}
		// Some high-bitrate channels (CCTV-13, CGTN ...) are copyright
		// restricted on the 1080p bkliveinfo path but play fine through the
		// 50fps TV-device path. During update scans we only probe bkliveinfo
		// to protect the device link quota, so do not drop those lines here.
		if s.gw.dev != nil && s.gw.dev.enabled() && s.gw.dev.isBackend(slug) &&
			(strings.Contains(msg, "iretcode=12") || strings.Contains(msg, "应版权方")) {
			return map[string]any{"ok": true, "slug": slug, "playlist_status": 200, "note": "1080p 受限，使用设备高码率线路", "checked_at": float64(time.Now().Unix())}, true
		}
		return map[string]any{"ok": false, "slug": slug, "playlist_status": rec.Code, "playlist_ms": round2(playlistMS), "error": msg}, true
	}
	var proxyPath, rawQuery string
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil {
			continue
		}
		proxyPath = u.Path
		if strings.HasSuffix(proxyPath, "/proxy.ts") || proxyPath == "/proxy.ts" {
			rawQuery = u.RawQuery
			break
		}
	}
	if proxyPath == "" || rawQuery == "" {
		return map[string]any{"ok": false, "slug": slug, "playlist_status": rec.Code, "playlist_ms": round2(playlistMS), "error": "播放列表中没有分片地址"}, true
	}
	if !strings.HasSuffix(proxyPath, "/proxy.ts") {
		proxyPath = "/proxy.ts"
	}
	segStart := time.Now()
	segReq := httptest.NewRequest(http.MethodGet, "http://gateway/proxy.ts?"+rawQuery, nil)
	segReq.Host = "gateway"
	segReq.Header.Set("Range", "bytes=0-131071")
	segRec := httptest.NewRecorder()
	s.gw.ServeHTTP(segRec, segReq)
	segMS := float64(time.Since(segStart).Microseconds()) / 1000
	data := segRec.Body.Bytes()
	if segRec.Code != 200 && segRec.Code != 206 {
		return map[string]any{
			"ok": false, "slug": slug,
			"playlist_status": 200, "playlist_ms": round2(playlistMS),
			"segment_status": segRec.Code, "segment_ms": round2(segMS),
			"error": fmt.Sprintf("分片 HTTP %d（耗时 %dms）", segRec.Code, int(segMS)),
		}, true
	}
	if len(data) == 0 {
		return map[string]any{"ok": false, "slug": slug, "playlist_status": 200, "segment_status": segRec.Code, "error": "分片内容为空"}, true
	}
	return map[string]any{
		"ok":              true,
		"slug":            slug,
		"playlist_status": 200,
		"playlist_ms":     round2(playlistMS),
		"segment_status":  segRec.Code,
		"segment_ms":      round2(segMS),
		"segment_bytes":   len(data),
		"bytes":           len(data),
		"total_ms":        float64(time.Since(start).Microseconds()) / 1000,
		"cache":           segRec.Header().Get("X-Cache"),
		"checked_at":      float64(time.Now().Unix()),
	}, true
}

// CheckLite runs the same availability check used by panel checks; used by the
// update engine to avoid blindly trusting whitelisted CCTV gateway URLs.
func (s *Service) CheckLite(slug string) (bool, string) {
	res, _ := s.Check(slug)
	if ok, _ := res["ok"].(bool); ok {
		return true, ""
	}
	msg, _ := res["error"].(string)
	if msg == "" {
		msg = "检测失败"
	}
	return false, msg
}
