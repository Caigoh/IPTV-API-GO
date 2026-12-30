package cctv

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func (g *Gateway) handleRoot(w http.ResponseWriter, r *http.Request) {
	base := g.baseFor(r)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "央视频 Go 原生网关运行中（统一路径：%s）\n\n全频道订阅: %s/all.m3u\n单频道 HLS: %s/<slug>.m3u8\n系统健康度: %s/health\n实时诊断:   %s/diag\n", g.mountPath, base, base, base, base)
}

func (g *Gateway) healthData() map[string]any {
	count, sizeMB, hitRate, hits, misses := g.cache.Stats()
	return map[string]any{
		"ok":         true,
		"version":    gatewayVersion,
		"mode":       "go-native",
		"uptime_sec": int(time.Since(g.started).Seconds()),
		"channels":   len(Catalog),
		"engine": map[string]any{
			"ready":               true,
			"session_valid":       true,
			"active_device_slots": 1,
			"heartbeat_count":     0,
			"guid":                "",
			"mode":                "bkliveinfo-1080p",
		},
		"ts_cache": map[string]any{
			"count": count, "size_mb": round2(sizeMB), "hit_rate": round2(hitRate),
			"hits": hits, "misses": misses,
		},
		"routes": []string{g.mountPath + "/", g.mountPath + "/all.m3u", g.mountPath + "/diag", g.mountPath + "/health", g.mountPath + "/<channel>.m3u8", g.mountPath + "/proxy.ts"},
	}
}

func (g *Gateway) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(g.healthData())
}

func round2(v float64) float64 { return float64(int(v*100+0.5)) / 100 }

func (g *Gateway) handleDiag(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, g.diagText())
}

func (g *Gateway) diagText() string {
	now := time.Now()
	info := []string{
		"====================================================",
		fmt.Sprintf("ysp-live Go 原生网关 诊断报告 (运行时间: %ds)", int(now.Sub(g.started).Seconds())),
		"架构: 纯 Go 单进程 · bkliveinfo 1080p · 无 Python/Node 外部组件",
		"单设备并发池状态: 就绪（Go 原生，无需外部 WASM 引擎）",
		"高码率设备状态 (0 路共用): 未使用（当前版本统一走 1080p bkliveinfo）",
	}
	count, sizeMB, hitRate, hits, misses := g.cache.Stats()
	info = append(info, fmt.Sprintf("分片内存缓存: 条目=%d, 占用=%.1fMB, 命中率=%.1f%% (命中:%d/未中:%d)", count, sizeMB, hitRate, hits, misses))
	info = append(info, "--- 频道状态列表 ---")
	for _, ch := range Catalog {
		st := g.states[ch.Slug]
		st.mu.Lock()
		mode, lastOK, lastErr := st.mode, st.lastOK, st.lastErr
		st.mu.Unlock()
		if mode == "" {
			mode = "idle"
		}
		age := "从未拉取"
		if !lastOK.IsZero() {
			age = fmt.Sprintf("%ds前", int(now.Sub(lastOK).Seconds()))
		}
		if lastErr == "" {
			lastErr = "无"
		}
		info = append(info, fmt.Sprintf("%s (%s) 模式=%s 上次刷新=%s 错误=%s", ch.Slug, ch.Name, mode, age, lastErr))
	}
	info = append(info, "--- 最近运行事件 (最新 30 条) ---")
	info = append(info, g.recentLogs()...)
	return strings.Join(info, "\n") + "\n"
}

func (g *Gateway) handleAllM3U(w http.ResponseWriter, r *http.Request) {
	base := g.baseFor(r)
	group := r.URL.Query().Get("group")
	k4 := strings.ToLower(r.URL.Query().Get("k4"))
	only4k := k4 == "1" || k4 == "true" || k4 == "yes"
	var b strings.Builder
	if g.epgURL != "" {
		fmt.Fprintf(&b, "#EXTM3U x-tvg-url=\"%s\"\n", g.epgURL)
	} else {
		b.WriteString("#EXTM3U\n")
	}
	for _, ch := range Catalog {
		if group != "" && !strings.Contains(ch.Group, group) {
			continue
		}
		if only4k && !strings.Contains(ch.Slug, "4k") && !strings.Contains(ch.Slug, "8k") {
			continue
		}
		fmt.Fprintf(&b, "#EXTINF:-1 tvg-id=\"%s\" tvg-name=\"%s\" tvg-logo=\"\" group-title=\"%s\",%s\n%s/%s.m3u8\n",
			attrEscape(ch.Name), attrEscape(ch.Name), attrEscape(ch.Group), ch.Name, base, ch.Slug)
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, b.String())
}

func attrEscape(s string) string {
	return strings.NewReplacer(`"`, `'`, "\n", " ", "\r", " ").Replace(s)
}

func (g *Gateway) handleChannelPlaylist(w http.ResponseWriter, r *http.Request) {
	slug := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".m3u8")
	ch := FindChannel(slug)
	if ch == nil {
		http.Error(w, "unknown channel", 404)
		return
	}
	st := g.states[ch.Slug]
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	raw, base, err := g.getPlaylist(ctx, st)
	if err != nil {
		http.Error(w, "upstream unavailable: "+err.Error(), 502)
		return
	}
	out := g.rewritePlaylist(raw, base, g.baseFor(r))
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, out)
}
