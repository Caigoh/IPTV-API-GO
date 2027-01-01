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
	devEnabled, devValid, devActive, devHB, _ := g.dev.stats()
	engMode := "bkliveinfo-1080p"
	if devEnabled {
		engMode = "device-highbitrate + bkliveinfo-1080p"
	}
	return map[string]any{
		"ok":         true,
		"version":    gatewayVersion,
		"mode":       "go-native",
		"uptime_sec": int(time.Since(g.started).Seconds()),
		"channels":   len(Catalog),
		"engine": map[string]any{
			"ready":                devValid || !devEnabled,
			"session_valid":        devValid,
			"high_bitrate_enabled": devEnabled,
			"active_device_slots":  maxInt(devActive, 1),
			"heartbeat_count":      devHB,
			"guid":                 "",
			"mode":                 engMode,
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
	devEnabled, devValid, devActive, devHB, devErr := g.dev.stats()
	devText := "已关闭（CCTV_HIGH_BITRATE=0），全部走 bkliveinfo 1080p"
	if devEnabled {
		if devValid {
			devText = fmt.Sprintf("会话有效（已缓存 %d 路，心跳 %d 次），26 个主频道走 50fps 高码率，其余走 1080p", devActive, devHB)
		} else {
			devText = "会话未就绪，自动回退 bkliveinfo 1080p"
			if devErr != "" {
				devText += "：" + devErr
			}
		}
	}
	info := []string{
		"====================================================",
		fmt.Sprintf("ysp-live Go 原生网关 诊断报告 (运行时间: %ds)", int(now.Sub(g.started).Seconds())),
		"架构: 纯 Go 单进程 · 主频道高码率设备线路 + 其余 bkliveinfo 1080p · 无 Python/Node 外部组件",
		"高码率设备状态: " + devText,
	}
	zapText := fmt.Sprintf("非 4K 频道先出 1080p，停留 %.0f 秒后自动升码率", g.zapDebounce.Seconds())
	if g.zapDebounce <= 0 {
		zapText = "已关闭（非 4K 频道直接走高码率设备线路，失败回退 1080p）"
	}
	info = append(info, "换台防抖: "+zapText)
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
	lowOnly := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("tier")), "1080")
	reqSeq := g.liveSeq.Add(1)
	raw, base, err := g.getPlaylistMode(ctx, st, lowOnly)
	if err != nil {
		http.Error(w, "upstream unavailable: "+err.Error(), 502)
		return
	}
	respSource := ""
	if !lowOnly {
		st.mu.Lock()
		source := timelineSource(st.mode)
		st.mu.Unlock()
		st.tlMu.Lock()
		prev := st.tl.source
		raw, base = st.tl.publish(source, raw, base, reqSeq, g.baseFor(r))
		respSource = st.tl.source
		st.tlMu.Unlock()
		if (prev == "bk" || prev == "engine") && respSource == "device" {
			g.logf("%s 直播播放列表已自动切换到高码率", ch.Slug)
		}
	}
	out := g.rewritePlaylist(raw, base, g.baseFor(r))
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if respSource != "" {
		w.Header().Set("X-YSP-Source", respSource)
	}
	_, _ = io.WriteString(w, out)
}
