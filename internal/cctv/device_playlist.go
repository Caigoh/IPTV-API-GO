package cctv

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (d *deviceResolver) fetchDevicePlaylistLocked(ctx context.Context, entry *deviceEntry) (string, string, error) {
	headers := d.playbackRequestHeaders(entry.playbackHeaders)
	base := entry.finalURL
	text := ""
	for depth := 0; depth < 3; depth++ {
		status, raw, err := d.doRequest(ctx, http.MethodGet, base, headers, nil, true)
		if err != nil {
			return "", "", err
		}
		if status < 200 || status >= 300 {
			return "", "", fmt.Errorf("upstream m3u8 HTTP %d", status)
		}
		text = string(raw)
		if !strings.HasPrefix(strings.TrimSpace(text), "#EXTM3U") {
			return "", "", fmt.Errorf("upstream m3u8 invalid")
		}
		if strings.Contains(text, "#EXT-X-STREAM-INF") {
			variant := pickBestVariant(base, text)
			if variant == "" {
				return "", "", fmt.Errorf("master playlist has no variant")
			}
			base = variant
			continue
		}
		break
	}
	if !entry.verified {
		if err := d.verifyDeviceSegment(ctx, text, base, headers); err != nil {
			return "", "", err
		}
		entry.verified = true
	}
	return text, base, nil
}

func (d *deviceResolver) verifyDeviceSegment(ctx context.Context, raw, base string, headers map[string]string) error {
	var segs []string
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s != "" && !strings.HasPrefix(s, "#") {
			segs = append(segs, resolveURL(base, s))
		}
	}
	if len(segs) == 0 {
		return fmt.Errorf("upstream m3u8 has no segments")
	}
	first := segs[0]
	h := map[string]string{}
	for k, v := range headers {
		h[k] = v
	}
	h["Range"] = "bytes=0-4095"
	status, body, err := d.doRequest(ctx, http.MethodGet, first, h, nil, true)
	if err != nil {
		return fmt.Errorf("upstream segment: %w", err)
	}
	if status != 200 && status != 206 {
		return fmt.Errorf("upstream segment HTTP %d", status)
	}
	if len(body) < 188 {
		return fmt.Errorf("upstream segment too small")
	}
	return nil
}

// Playlist returns a ready-to-rewrite high-bitrate HLS playlist together with
// the playback headers needed by the segment proxy. The caller holds the
// channel refresh lock, so all device API calls are serialized here.
func (d *deviceResolver) Playlist(ctx context.Context, slug string) (raw, base string, headers map[string]string, rate string, err error) {
	if !d.enabled() || !d.isBackend(slug) {
		return "", "", nil, "", fmt.Errorf("high-bitrate path disabled")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err = ctx.Err(); err != nil {
		return "", "", nil, "", err
	}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			delete(d.entries, slug)
			if isSessionInvalidatingError(err) {
				if strings.Contains(strings.ToLower(err.Error()), "http 400") {
					// Upstream marks a device profile as rate-limited by
					// returning HTTP 400 for every live/v1/01 call. Rotate to
					// a fresh device profile (max once per 5 min, 5 per day).
					if !d.rotateIdentityLocked() {
						break
					}
					err = fmt.Errorf("device identity rotated after HTTP 400; retrying later")
					break
				} else {
					// Throttle session rebuilds: a burst of errors during a
					// full source scan must not turn into an app_start storm.
					if !d.lastResetAt.IsZero() && time.Since(d.lastResetAt) < 30*time.Second {
						break
					}
					d.lastResetAt = time.Now()
					d.sessionKey = ""
					d.sessionAt = time.Time{}
					d.sessionReady.Store(false)
				}
			}
			select {
			case <-ctx.Done():
				return "", "", nil, "", ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		entry, e := d.resolveEntryLocked(ctx, slug)
		if e != nil {
			err = e
			continue
		}
		raw, base, e = d.fetchDevicePlaylistLocked(ctx, entry)
		if e == nil {
			d.lastBootstrapErr = ""
			d.sessionReady.Store(true)
			return raw, base, entry.playbackHeaders, entry.rate, nil
		}
		err = e
	}
	d.lastBootstrapErr = err.Error()
	return "", "", nil, "", err
}

func isSessionInvalidatingError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, sub := range []string{
		"app/start", "decrypt", "session key", "missing encrypted session key",
		"live/v1/01 http 400", "live/v1/01 http 401", "live/v1/01 http 403",
		"live/v1/02 http 400", "live/v1/02 http 401", "live/v1/02 http 403",
		"vdn http 400", "vdn http 401", "vdn http 403",
		"no usable url", "missing videos",
	} {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// stats reports high-bitrate resolver state for health and diag endpoints.

// rotateIdentityLocked replaces the current device profile with a fresh one
// from the legacy device pool. Mirrors the original ysp-live 400 recovery.
func (d *deviceResolver) rotateIdentityLocked() bool {
	now := time.Now()
	if !d.lastWipeAt.IsZero() && now.Sub(d.lastWipeAt) < 5*time.Minute {
		return false
	}
	day := now.Format("2006-01-02")
	if d.wipeDay != day {
		d.wipeDay = day
		d.wipeCount = 0
	}
	if d.wipeCount >= 5 {
		return false
	}
	d.lastWipeAt = now
	d.wipeCount++
	st := defaultDeviceState()
	d.state = st
	d.identity = nil
	d.sessionKey = ""
	d.cloudGUID = ""
	d.sessionAt = time.Time{}
	d.sessionReady.Store(false)
	d.entries = map[string]*deviceEntry{}
	d.activeEntries.Store(0)
	d.lastResetAt = time.Time{}
	saveDeviceState(d.statePath, st)
	if d.gw != nil {
		d.gw.logf("央视频设备身份触发 400，已更换新设备档案（%s，今日第 %d 次）", st.ProfileSource, d.wipeCount)
	}
	return true
}
