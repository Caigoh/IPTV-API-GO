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
	st.mu.Lock()
	raw, base, fetched, retryAt, lastErrOld := st.raw, st.base, st.fetchTime, st.retryAt, st.lastErr
	st.mu.Unlock()

	if raw != "" {
		// Long-idle channel: do one refresh before returning so the player does
		// not receive an expired HLS window after switching channels.
		if time.Since(fetched) > 15*time.Second && (retryAt.IsZero() || time.Now().After(retryAt)) {
			st.refreshMu.Lock()
			_ = g.refreshPlaylist(ctx, st)
			st.refreshMu.Unlock()
			st.mu.Lock()
			raw, base = st.raw, st.base
			st.mu.Unlock()
		}
		g.touchActive(st)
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
	if err := g.refreshPlaylist(ctx, st); err != nil {
		return "", "", err
	}
	st.mu.Lock()
	raw, base = st.raw, st.base
	st.mu.Unlock()
	g.touchActive(st)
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

	raw, base, headers, alts, info, shift, err := g.fetchPlaylistWithCache(ctx, st)
	now := time.Now()
	if err == nil {
		st.mu.Lock()
		st.raw, st.base, st.fetchTime, st.lastOK, st.lastErr, st.mode = raw, base, now, now, "", "go-bkliveinfo"
		st.failCount, st.retryAt = 0, time.Time{}
		if info != nil {
			st.info, st.infoAt, st.infoShift = info, now, shift
		}
		st.mu.Unlock()
		g.rememberHeaders(base, raw, headers, alts)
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
	st.retryAt = now.Add(wait)
	oldRaw := st.raw != ""
	st.mu.Unlock()
	g.logf("%s 刷新失败（%v 后重试）: %v", st.ch.Slug, wait, err)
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
