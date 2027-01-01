package cctv

import (
	"context"
	"fmt"
	"time"
)

const (
	// playlistRefreshAfter is how old a cached playlist may get before a
	// background refresh starts. Playlist requests always return the cached
	// copy immediately, so refresh latency never reaches the player.
	playlistRefreshAfter = 4 * time.Second
	// playInfoTTL reuses bkliveinfo addresses across playlist polls (legacy
	// BK_LIVE_URL_TTL behaviour) instead of signing a new cKey on every poll.
	playInfoTTL = 45 * time.Second
	// verifyFirstSegmentTTL skips re-probing the same upstream playlist for a
	// short period; a segment failure still triggers fallback in the proxy.
	verifyFirstSegmentTTL = 25 * time.Second
)

func (g *Gateway) getPlaylist(ctx context.Context, st *chanState) (string, string, error) {
	return g.getPlaylistMode(ctx, st, false)
}

// getPlaylistMode serves the channel playlist. lowOnly is used by internal
// update-time checks and speed probes so scanning all channels never burns the
// single TV-device link quota; real player requests keep the high-bitrate path.
func (g *Gateway) getPlaylistMode(ctx context.Context, st *chanState, lowOnly bool) (string, string, error) {
	// Mirrors ysp-live zap debounce: a player tuning into a non-4K channel
	// gets 1080p immediately; the device high-bitrate path is prefetched in
	// the background and takes over once the viewer stays on the channel.
	serveLow := lowOnly
	if !lowOnly && g.dev != nil && g.dev.enabled() && g.dev.isBackend(st.ch.Slug) {
		if g.zapDebouncedRequest(st) {
			serveLow = true
		}
	}
	st.mu.Lock()
	raw, base, fetched, retryAt, lastErrOld := st.raw, st.base, st.fetchTime, st.retryAt, st.lastErr
	st.mu.Unlock()

	if raw != "" {
		// Long-idle channel: do one refresh before returning so the player does
		// not receive an expired HLS window after switching channels.
		if time.Since(fetched) > 15*time.Second && (retryAt.IsZero() || time.Now().After(retryAt)) {
			st.refreshMu.Lock()
			_ = g.refreshPlaylistMode(ctx, st, serveLow)
			st.refreshMu.Unlock()
			st.mu.Lock()
			raw, base = st.raw, st.base
			st.mu.Unlock()
		}
		if !lowOnly {
			g.touchActive(st)
		}
		return raw, base, nil
	}
	if !retryAt.IsZero() && time.Now().Before(retryAt) {
		if lastErrOld != "" {
			return "", "", fmt.Errorf("%s", lastErrOld)
		}
		return "", "", fmt.Errorf("上游暂时不可用，稍后重试")
	}

	st.refreshMu.Lock()
	defer st.refreshMu.Unlock()
	st.mu.Lock()
	raw, base, fetched, retryAt = st.raw, st.base, st.fetchTime, st.retryAt
	st.mu.Unlock()
	if raw != "" {
		return raw, base, nil
	}
	if !retryAt.IsZero() && time.Now().Before(retryAt) {
		return "", "", fmt.Errorf("%s", lastErrOld)
	}
	if err := g.refreshPlaylistMode(ctx, st, serveLow); err != nil {
		// Like ysp-live: if the debounced 1080p bkliveinfo path has no usable
		// stream (e.g. copyright-restricted CCTV-11/12/13/CGTN channels), bypass
		// the debounce and try the device high-bitrate path immediately.
		if serveLow && !lowOnly {
			g.cancelZapPending(st.ch.Slug)
			if derr := g.refreshPlaylistMode(ctx, st, false); derr == nil {
				st.mu.Lock()
				raw, base = st.raw, st.base
				st.mu.Unlock()
				g.touchActive(st)
				return raw, base, nil
			}
		}
		return "", "", err
	}
	st.mu.Lock()
	raw, base = st.raw, st.base
	st.mu.Unlock()
	if !lowOnly {
		g.touchActive(st)
	}
	return raw, base, nil
}

// touchActive keeps a channel in the active set for 45s after its last
// playlist request and starts a background refresher that keeps the HLS
// window fresh independently of the player's poll timing.
func (g *Gateway) touchActive(st *chanState) {
	st.mu.Lock()
	st.activeUntil = time.Now().Add(45 * time.Second)
	start := !st.refresherActive
	if start {
		st.refresherActive = true
	}
	st.mu.Unlock()
	if start {
		go g.playlistRefresher(st)
	}
}

func (g *Gateway) playlistRefresher(st *chanState) {
	for {
		st.mu.Lock()
		if time.Now().After(st.activeUntil) {
			st.refresherActive = false
			st.mu.Unlock()
			return
		}
		age := time.Since(st.fetchTime)
		retryAt := st.retryAt
		st.mu.Unlock()

		wait := playlistRefreshAfter - age
		if wait < 200*time.Millisecond {
			wait = 200 * time.Millisecond
		}
		if wait > 2*time.Second {
			wait = 2 * time.Second
		}
		select {
		case <-time.After(wait):
		}
		st.mu.Lock()
		if time.Now().After(st.activeUntil) {
			st.refresherActive = false
			st.mu.Unlock()
			return
		}
		age = time.Since(st.fetchTime)
		retryAt = st.retryAt
		st.mu.Unlock()
		if age < playlistRefreshAfter || (!retryAt.IsZero() && time.Now().Before(retryAt)) {
			continue
		}
		if st.refreshMu.TryLock() {
			rctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = g.refreshPlaylist(rctx, st)
			cancel()
			st.refreshMu.Unlock()
		}
	}
}

// refreshPlaylist must be called with st.refreshMu held. It keeps the old
// playlist when an upstream refresh fails and applies exponential backoff.
func (g *Gateway) refreshPlaylist(ctx context.Context, st *chanState) error {
	return g.refreshPlaylistMode(ctx, st, false)
}

func (g *Gateway) refreshPlaylistMode(ctx context.Context, st *chanState, lowOnly bool) error {
	st.mu.Lock()
	if st.raw != "" && time.Since(st.fetchTime) < playlistRefreshAfter {
		st.mu.Unlock()
		return nil
	}
	retryAt := st.retryAt
	st.mu.Unlock()
	if !retryAt.IsZero() && time.Now().Before(retryAt) {
		return fmt.Errorf("上游暂时不可用，稍后重试")
	}

	if !lowOnly && g.dev != nil && g.dev.enabled() && g.dev.isBackend(st.ch.Slug) && g.highBitrateUpgradeAllowed(st.ch.Slug) {
		st.mu.Lock()
		devRetry := st.devRetryAt
		st.mu.Unlock()
		if devRetry.IsZero() || time.Now().After(devRetry) {
			dctx, dcancel := context.WithTimeout(ctx, 12*time.Second)
			draw, dbase, dheaders, drate, derr := g.dev.Playlist(dctx, st.ch.Slug)
			dcancel()
			if derr == nil {
				// Publish segment headers before the new playlist becomes
				// visible so a player request cannot hit the proxy in between
				// and receive a 403/502 from missing device signatures.
				g.rememberHeaders(dbase, draw, dheaders, nil)
				now := time.Now()
				st.mu.Lock()
				st.raw, st.base, st.fetchTime, st.lastOK, st.lastErr = draw, dbase, now, now, ""
				st.mode = "go-device-" + rateLabel(drate)
				st.failCount, st.retryAt = 0, time.Time{}
				st.devFailCount, st.devRetryAt = 0, time.Time{}
				st.mu.Unlock()
				g.logf("%s 高码率线路刷新成功（%s）", st.ch.Slug, rateLabel(drate))
				return nil
			}
			now := time.Now()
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
			g.logf("%s 高码率线路不可用，回退 1080p（%v 后重试）: %v", st.ch.Slug, wait, derr)
		}
	}

	raw, base, headers, alts, info, shift, err := g.fetchPlaylistWithCache(ctx, st)
	now := time.Now()
	if err == nil {
		raw = st.mergeBKWindow(raw, base)
		g.rememberHeaders(base, raw, headers, alts)
		st.mu.Lock()
		st.raw, st.base, st.fetchTime, st.lastOK, st.lastErr, st.mode = raw, base, now, now, "", "go-bkliveinfo"
		st.failCount, st.retryAt = 0, time.Time{}
		if info != nil {
			st.info, st.infoAt, st.infoShift = info, now, shift
		}
		st.mu.Unlock()
		g.logf("%s 刷新成功", st.ch.Slug)
		return nil
	}

	st.mu.Lock()
	st.lastErr = err.Error()
	st.failCount++
	if st.info != nil && time.Since(st.infoAt) > playInfoTTL {
		st.info = nil
	}
	wait := time.Duration(5<<minInt(st.failCount-1, 3)) * time.Second
	if wait > 40*time.Second {
		wait = 40 * time.Second
	}
	if lowOnly {
		// Internal update probes must not leave a retry cooldown that blocks a
		// real player request (copyright-restricted channels are expected to
		// fail 1080p and fall back to the device path immediately).
		st.retryAt = time.Time{}
	} else {
		st.retryAt = now.Add(wait)
	}
	oldRaw := st.raw != ""
	st.mu.Unlock()
	if lowOnly {
		g.logf("%s 1080p 探测失败: %v", st.ch.Slug, err)
	} else {
		g.logf("%s 刷新失败（%v 后重试）: %v", st.ch.Slug, wait, err)
	}
	if oldRaw {
		return nil // keep serving the previous playlist; caller will use st.raw
	}
	return err
}

func (g *Gateway) fetchPlaylistWithCache(ctx context.Context, st *chanState) (raw, finalURL string, headers map[string]string, alts []string, info *PlayInfo, shift bool, err error) {
	st.mu.Lock()
	ci, ciAt, ciShift := st.info, st.infoAt, st.infoShift
	st.mu.Unlock()
	if ci != nil && time.Since(ciAt) < playInfoTTL {
		if body, fu, e := g.tryPlaylistURLs(ctx, st, ci.URLs, ci.Headers); e == nil {
			return body, fu, ci.Headers, ci.URLs, ci, ciShift, nil
		}
	}
	return g.fetchFreshInfo(ctx, st)
}

// fetchFreshInfo mirrors legacy 1080p failover: live bkliveinfo first, then a
// 20s timeshift request after 403 so the playback CDN pool is used.
func (g *Gateway) fetchFreshInfo(ctx context.Context, st *chanState) (raw, finalURL string, headers map[string]string, alts []string, info *PlayInfo, shift bool, err error) {
	var lastErr error
	timeshift := false
	for round := 0; round < 4; round++ {
		if round > 0 {
			select {
			case <-ctx.Done():
				return "", "", nil, nil, nil, false, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		playbackTime := 0
		if timeshift || round > 0 {
			playbackTime = int(time.Now().Unix()) - 20
			timeshift = true
		}
		inf, e := FetchPlayInfo(ctx, st.ch, playbackTime)
		if e != nil {
			lastErr = e
			continue
		}
		body, fu, e := g.tryPlaylistURLs(ctx, st, inf.URLs, inf.Headers)
		if e == nil {
			return body, fu, inf.Headers, inf.URLs, inf, timeshift, nil
		}
		lastErr = e
		if stringsContainsAny(lastErr.Error(), "403", "upstream segment") {
			timeshift = true
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有可用上游地址")
	}
	return "", "", nil, nil, nil, false, fmt.Errorf("upstream unavailable: %w", lastErr)
}

func (g *Gateway) tryPlaylistURLs(ctx context.Context, st *chanState, urls []string, headers map[string]string) (string, string, error) {
	var lastErr error
	for _, u := range g.orderURLs(urls) {
		body, fu, e := g.fetchMediaPlaylist(ctx, u, headers, 0)
		if e != nil {
			lastErr = e
			continue
		}
		st.mu.Lock()
		verified := fu == st.verifiedBase && time.Since(st.verifiedAt) < verifyFirstSegmentTTL
		st.mu.Unlock()
		if !verified {
			if e = g.verifyFirstSegment(ctx, body, fu, headers); e != nil {
				lastErr = fmt.Errorf("upstream segment: %w", e)
				continue
			}
			st.mu.Lock()
			st.verifiedBase, st.verifiedAt = fu, time.Now()
			st.mu.Unlock()
		}
		return body, fu, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有可用上游地址")
	}
	return "", "", lastErr
}

func rateLabel(rate string) string {
	switch rate {
	case "36p":
		return "36M"
	case "10p":
		return "10M"
	case "":
		return "高码率"
	default:
		return rate
	}
}
