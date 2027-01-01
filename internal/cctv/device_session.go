package cctv

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var getenv = os.Getenv

type deviceEntry struct {
	slug            string
	liveID          string
	finalURL        string
	playbackHeaders map[string]string
	androidID       string
	rate            string
	rateName        string
	refreshedAt     time.Time
	expiresAt       time.Time
	verified        bool
}

// deviceResolver implements the legacy Yangshipin TV-device protocol that
// yields the high-bitrate (10M/36M) 50fps live streams for CCTV's main
// channels. It is deliberately small: session bootstrap, heartbeat and the
// three live resolution calls, with 1080p bkliveinfo kept as fallback.
type deviceResolver struct {
	gw *Gateway

	mu               sync.Mutex
	statePath        string
	state            *deviceState
	client           *http.Client
	mediaClient      *http.Client
	identity         *deviceIdentity
	sessionKey       string
	cloudGUID        string
	sessionAt        time.Time
	hbStarted        bool
	heartbeatCount   atomic.Int64
	sessionReady     atomic.Bool
	activeEntries    atomic.Int32
	lastControlAt    time.Time
	lastResetAt      time.Time
	warmRetryStarted bool
	lastWipeAt       time.Time
	wipeDay          string
	wipeCount        int
	entries          map[string]*deviceEntry
	disabled         bool
	lastBootstrapErr string
}

func newDeviceResolver(gw *Gateway) *deviceResolver {
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Timeout: 10 * time.Second, Transport: newCCTVTransport(true), Jar: jar}
	mediaClient := &http.Client{Timeout: 8 * time.Second, Transport: newCCTVTransport(true)}
	return &deviceResolver{
		gw: gw, client: client, mediaClient: mediaClient, entries: map[string]*deviceEntry{},
		disabled: strings.EqualFold(strings.TrimSpace(envOr("CCTV_HIGH_BITRATE", "1")), "0") ||
			strings.EqualFold(strings.TrimSpace(envOr("CCTV_HIGH_BITRATE", "1")), "false"),
	}
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return def
}

func (d *deviceResolver) setStatePath(path string) {
	d.mu.Lock()
	d.statePath = path
	d.mu.Unlock()
}

func (d *deviceResolver) enabled() bool {
	return d != nil && !d.disabled
}

func (d *deviceResolver) isBackend(slug string) bool {
	_, ok := devBackendLiveIDs[strings.ToLower(slug)]
	return ok
}

// Warm bootstraps the device session in the background so the first channel
// switch already has the high-bitrate path ready.
func (d *deviceResolver) Warm() {
	if !d.enabled() {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.ensureSessionLocked(context.Background()); err != nil {
		d.lastBootstrapErr = err.Error()
		d.sessionReady.Store(false)
		if !d.warmRetryStarted {
			d.warmRetryStarted = true
			go d.warmRetryLoop()
		}
		d.gw.logf("央视频高码率会话初始化失败，暂走 1080p，60 秒后自动重试: %v", err)
		return
	}
	d.gw.logf("央视频高码率设备会话已就绪（50fps / 10M 码率线路可用）")
}

// warmRetryLoop keeps trying to bootstrap the device session after the first
// attempt failed (for example because the upstream briefly rate-limited the
// device API), so the high-bitrate path recovers without a restart.
func (d *deviceResolver) warmRetryLoop() {
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for range t.C {
		if !d.enabled() {
			return
		}
		d.mu.Lock()
		if d.sessionKey != "" && time.Since(d.sessionAt) < 90*time.Minute {
			d.mu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err := d.ensureSessionLocked(ctx)
		cancel()
		if err == nil {
			d.warmRetryStarted = false
			d.gw.logf("央视频高码率设备会话已恢复（50fps / 10M 码率线路可用）")
			d.mu.Unlock()
			return
		}
		d.lastBootstrapErr = err.Error()
		d.sessionReady.Store(false)
		d.mu.Unlock()
	}
}

func (d *deviceResolver) ensureStateLocked() *deviceState {
	if d.state == nil {
		path := d.statePath
		if path == "" {
			path = "/iptv-go/config/.snapshot/cctv_device.json"
		}
		st, _ := loadDeviceState(path)
		d.state = st
	}
	return d.state
}

func (d *deviceResolver) ensureSessionLocked(ctx context.Context) error {
	st := d.ensureStateLocked()
	if d.sessionKey != "" && time.Since(d.sessionAt) < 90*time.Minute {
		return nil
	}
	id := newDeviceIdentity(st)
	d.identity = id
	if err := d.appStartLocked(ctx, st, id); err != nil {
		return err
	}
	guid, regErr := d.cloudRegistrationLocked(ctx, st, id)
	if guid == "" {
		// Some egress IPs get result=2 from the cloud-registration endpoint
		// while app/start and live/v1/01 still work. Keep the device session
		// usable and fall back to any previously stored guid, matching the
		// legacy resolver's tolerance for an unregistered device.
		guid = st.CloudGUID
	}
	if regErr != nil && guid == "" {
		d.lastBootstrapErr = "cloud register: " + regErr.Error()
	}
	now := nowSeconds()
	st.XUID = id.xuid
	st.UpdatedAt = now
	if guid != "" {
		st.CloudGUID = guid
		if st.RegisteredAt <= 0 {
			st.RegisteredAt = now
		}
	}
	d.cloudGUID = guid
	saveDeviceState(d.statePath, st)
	if hbErr := d.heartbeatLocked(ctx, st, id, guid); hbErr != nil {
		// Device telemetry is best-effort; a rejected heartbeat must not drop
		// the high-bitrate playback path.
		d.gw.logf("央视频心跳上报失败（继续使用高码率会话）: %v", hbErr)
	} else {
		d.heartbeatCount.Add(1)
	}
	d.sessionAt = time.Now()
	d.sessionReady.Store(true)
	if !d.hbStarted {
		d.hbStarted = true
		go d.heartbeatLoop()
	}
	return nil
}

func (d *deviceResolver) heartbeatLoop() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for range t.C {
		d.mu.Lock()
		if d.sessionKey == "" || d.identity == nil || d.state == nil {
			d.mu.Unlock()
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err := d.heartbeatLocked(ctx, d.state, d.identity, d.cloudGUID)
		cancel()
		if err == nil {
			d.heartbeatCount.Add(1)
		} else {
			low := strings.ToLower(err.Error())
			if isSessionInvalidatingError(err) || strings.Contains(low, "rejected") || strings.Contains(low, "http 400") || strings.Contains(low, "http 401") || strings.Contains(low, "http 403") {
				d.sessionKey = ""
				d.sessionAt = time.Time{}
				d.sessionReady.Store(false)
				d.gw.logf("央视频心跳被拒绝，清空设备会话等待重建: %v", err)
			} else {
				d.gw.logf("央视频心跳失败（保留会话）: %v", err)
			}
		}
		d.mu.Unlock()
	}
}

// paceControlLocked mirrors the legacy one-control-request-per-second pacing.
// Bursting app_start/live/v1 calls during a full source update trips upstream
// risk control and invalidates the device session.
func (d *deviceResolver) paceControlLocked(ctx context.Context) error {
	if !d.lastControlAt.IsZero() {
		if wait := deviceControlInterval - time.Since(d.lastControlAt); wait > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}
	}
	return nil
}

func (d *deviceResolver) doRequest(ctx context.Context, method, rawURL string, headers map[string]string, body []byte, media bool) (int, []byte, error) {
	if !media {
		if err := d.paceControlLocked(ctx); err != nil {
			return 0, nil, err
		}
		defer func() { d.lastControlAt = time.Now() }()
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header[k] = []string{v}
	}
	cl := d.client
	if media {
		cl = d.mediaClient
	}
	resp, err := cl.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Encoding")), "gzip") {
		if zr, e := gzip.NewReader(bytes.NewReader(raw)); e == nil {
			if b, e2 := io.ReadAll(io.LimitReader(zr, 4<<20)); e2 == nil {
				raw = b
			}
			zr.Close()
		}
	}
	return resp.StatusCode, raw, nil
}

func (d *deviceResolver) postJSONLocked(ctx context.Context, rawURL string, headers map[string]string, body any) (int, []byte, map[string]any, error) {
	payload, _ := json.Marshal(body)
	status, data, err := d.doRequest(ctx, http.MethodPost, rawURL, headers, payload, false)
	if err != nil {
		return status, nil, nil, err
	}
	var m map[string]any
	_ = json.Unmarshal(data, &m)
	return status, data, m, nil
}

func (d *deviceResolver) stats() (enabled, sessionValid bool, active int, heartbeats int, lastErr string) {
	if d == nil {
		return false, false, 0, 0, ""
	}
	enabled = !d.disabled
	heartbeats = int(d.heartbeatCount.Load())
	if !d.mu.TryLock() {
		return enabled, d.sessionReady.Load(), int(d.activeEntries.Load()), heartbeats, ""
	}
	defer d.mu.Unlock()
	sessionValid = d.sessionKey != "" && time.Since(d.sessionAt) < 90*time.Minute
	now := time.Now()
	for _, e := range d.entries {
		if now.Before(e.expiresAt) {
			active++
		}
	}
	d.sessionReady.Store(sessionValid)
	d.activeEntries.Store(int32(active))
	return enabled, sessionValid, active, heartbeats, d.lastBootstrapErr
}
