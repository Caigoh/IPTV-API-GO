package cctv

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// The original ysp-live serves non-4K channels as 1080p bkliveinfo first and
// only upgrades to the TV-device high-bitrate stream after the viewer stays on
// the channel for zapDebounce (default 10s). This avoids blocking every channel
// switch on device API calls, prevents rapid zapping from exhausting the
// upstream device quota, and keeps old TVs from receiving a sudden 10M stream.
const defaultZapDebounceSeconds = 10.0

func zapDebounceFromEnv() time.Duration {
	raw := strings.TrimSpace(getenv("CCTV_ZAP_DEBOUNCE"))
	if raw == "" {
		return time.Duration(defaultZapDebounceSeconds * float64(time.Second))
	}
	sec, err := strconv.ParseFloat(raw, 64)
	if err != nil || sec < 0 {
		return time.Duration(defaultZapDebounceSeconds * float64(time.Second))
	}
	return time.Duration(sec * float64(time.Second))
}

func isTrue4KChannel(slug string) bool {
	switch strings.ToLower(slug) {
	case "cctv4k", "cctv8k", "cctv164k":
		return true
	}
	return false
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

// hasFreshDevicePlayback reports whether this channel already has a valid
// high-bitrate cache entry (mirrors the original zap_debounced fresh-cache and
// linked-device-session bypasses).
func (g *Gateway) hasFreshDevicePlayback(st *chanState) bool {
	slug := strings.ToLower(st.ch.Slug)
	if g.dev != nil && g.dev.hasFreshEntry(slug, 30*time.Second) {
		return true
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.raw != "" && strings.HasPrefix(st.mode, "go-device-") &&
		!st.lastOK.IsZero() && time.Since(st.lastOK) < 60*time.Second
}

// zapDebouncedRequest records channel access and decides whether the caller
// should be served 1080p while a delayed high-bitrate prefetch is scheduled.
// It mirrors ysp-live's zap_debounced() for non-4K backend channels.
func (g *Gateway) zapDebouncedRequest(st *chanState) bool {
	slug := strings.ToLower(st.ch.Slug)
	if g.zapDebounce <= 0 || isTrue4KChannel(slug) {
		return false
	}
	if g.dev == nil || !g.dev.enabled() || !g.dev.isBackend(slug) {
		return false
	}
	now := time.Now()
	g.zapMu.Lock()
	g.zapLastChannel = slug
	g.zapLastAccess[slug] = now
	g.zapMu.Unlock()

	if g.hasFreshDevicePlayback(st) {
		return false
	}

	debounce := g.zapDebounce
	g.zapMu.Lock()
	defer g.zapMu.Unlock()
	if g.zapPendingChannels[slug] {
		return true
	}
	zt := g.zapTimes[slug]
	if zt.IsZero() || now.Sub(zt) > maxDuration(debounce*3, 30*time.Second) {
		zt = now
		g.zapTimes[slug] = now
	}
	if now.Sub(zt) < debounce {
		g.zapPendingChannels[slug] = true
		g.zapGenerations[slug]++
		gen := g.zapGenerations[slug]
		delay := debounce - now.Sub(zt)
		if delay < 100*time.Millisecond {
			delay = 100 * time.Millisecond
		}
		go g.zapResolveWorker(slug, gen, delay)
		g.logf("%s 换台防抖：先出 1080p，停留后自动升码率", slug)
		return true
	}
	return false
}

// highBitrateUpgradeAllowed gates background and foreground device refreshes
// so a channel inside its debounce window stays on 1080p.
func (g *Gateway) highBitrateUpgradeAllowed(slug string) bool {
	slug = strings.ToLower(slug)
	if g.zapDebounce <= 0 || isTrue4KChannel(slug) {
		return true
	}
	g.zapMu.Lock()
	defer g.zapMu.Unlock()
	return !g.zapPendingChannels[slug]
}

func (g *Gateway) cancelZapPending(slug string) {
	slug = strings.ToLower(slug)
	g.zapMu.Lock()
	g.zapGenerations[slug]++
	delete(g.zapPendingChannels, slug)
	g.zapMu.Unlock()
}

func (g *Gateway) clearZapPending(slug string, gen int) {
	g.zapMu.Lock()
	defer g.zapMu.Unlock()
	if g.zapGenerations[slug] == gen {
		delete(g.zapPendingChannels, slug)
	}
}

func (g *Gateway) zapResolveWorker(slug string, gen int, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	<-timer.C

	now := time.Now()
	g.zapMu.Lock()
	if g.zapGenerations[slug] != gen {
		g.zapMu.Unlock()
		return
	}
	lastAcc := g.zapLastAccess[slug]
	if now.Sub(lastAcc) > maxDuration(delay+2*time.Second, 12*time.Second) ||
		(g.zapLastChannel != slug && now.Sub(lastAcc) > 3500*time.Millisecond) {
		delete(g.zapPendingChannels, slug)
		delete(g.zapTimes, slug)
		g.zapMu.Unlock()
		return
	}
	g.zapMu.Unlock()

	st := g.states[slug]
	if st == nil {
		g.clearZapPending(slug, gen)
		return
	}
	if !st.refreshMu.TryLock() {
		g.clearZapPending(slug, gen)
		return
	}
	defer st.refreshMu.Unlock()

	now = time.Now()
	g.zapMu.Lock()
	stillActive := g.zapGenerations[slug] == gen && g.zapLastChannel == slug &&
		now.Sub(g.zapLastAccess[slug]) <= maxDuration(delay+2*time.Second, 12*time.Second)
	g.zapMu.Unlock()
	if !stillActive {
		g.clearZapPending(slug, gen)
		return
	}

	st.mu.Lock()
	devRetry := st.devRetryAt
	st.mu.Unlock()
	if !devRetry.IsZero() && time.Now().Before(devRetry) {
		g.clearZapPending(slug, gen)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	draw, dbase, dheaders, drate, err := g.dev.Playlist(ctx, slug)
	cancel()
	if err == nil {
		g.rememberHeaders(dbase, draw, dheaders, nil)
		now = time.Now()
		st.mu.Lock()
		st.raw, st.base, st.fetchTime, st.lastOK, st.lastErr = draw, dbase, now, now, ""
		st.mode = "go-device-" + rateLabel(drate)
		st.failCount, st.retryAt = 0, time.Time{}
		st.devFailCount, st.devRetryAt = 0, time.Time{}
		st.mu.Unlock()
		g.logf("%s 高码率后台预取完成，继续停留将自动升级", slug)
	} else {
		now = time.Now()
		st.mu.Lock()
		st.devFailCount++
		wait := 15 * time.Second
		if st.devFailCount == 2 {
			wait = 60 * time.Second
		} else if st.devFailCount >= 3 {
			wait = 120 * time.Second
		}
		st.devRetryAt = now.Add(wait)
		st.mu.Unlock()
		g.logf("%s 高码率后台预取失败，继续 1080p（%v 后重试）: %v", slug, wait, err)
	}
	g.clearZapPending(slug, gen)
}
