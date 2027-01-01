package cctv

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// hasFreshEntry reports whether slug still has a cached high-bitrate entry
// with more than minRemaining lifetime left. Used by the zap-debounce check to
// let recently tuned channels go straight back to high bitrate.
func (d *deviceResolver) hasFreshEntry(slug string, minRemaining time.Duration) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.entries[strings.ToLower(slug)]
	return e != nil && time.Until(e.expiresAt) > minRemaining
}

func (d *deviceResolver) resolveEntryLocked(ctx context.Context, slug string) (*deviceEntry, error) {
	if e := d.entries[slug]; e != nil && time.Now().Before(e.expiresAt) {
		return e, nil
	}
	// One TV device allows only a few concurrent high-bitrate links; keep the
	// local cache bounded to six channels, evicting the least recently used.
	for len(d.entries) >= 6 {
		var oldestSlug string
		var oldest time.Time
		for k, v := range d.entries {
			if oldestSlug == "" || v.refreshedAt.Before(oldest) {
				oldestSlug, oldest = k, v.refreshedAt
			}
		}
		if oldestSlug == "" {
			break
		}
		delete(d.entries, oldestSlug)
	}
	st := d.ensureStateLocked()
	if err := d.ensureSessionLocked(ctx); err != nil {
		return nil, err
	}
	liveID := devBackendLiveIDs[slug]
	if liveID == "" {
		return nil, fmt.Errorf("unknown high-bitrate channel %s", slug)
	}
	hdr := freshDeviceHeaders(d.identity.headers, "application/json", "application/json", 0)
	body := map[string]any{
		"screenParam": st.ScreenParam, "rate": "", "systemType": "ios", "model": st.CastModel,
		"id": liveID, "userId": devLiveUserID, "clientSign": "cctvVideo",
		"deviceId": map[string]string{"serial": "", "imei": "", "android_id": ""},
	}
	status, raw, m, err := d.postJSONLocked(ctx, devLiveV101, hdr, body)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("live/v1/01 HTTP %d: %s", status, truncRunes(string(raw), 160))
	}
	liveURL, rate, rateName, err := parseLive01(m)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(liveURL, "http://") && !strings.HasPrefix(liveURL, "https://") {
		liveURL, err = aesGCMDecryptB64(liveURL, d.sessionKey)
		if err != nil {
			return nil, fmt.Errorf("live/v1/01 URL decrypt failed: %w", err)
		}
	}
	// live/v1/02: encrypted appSecret for VDN signing.
	encEmpty, err := aesGCMEncryptB64("", d.sessionKey)
	if err != nil {
		return nil, err
	}
	hdr = freshDeviceHeaders(d.identity.headers, "application/json", "application/json", 0)
	status, raw, m, err = d.postJSONLocked(ctx, devLiveV102, hdr, map[string]any{"guid": encEmpty})
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("live/v1/02 HTTP %d: %s", status, truncRunes(string(raw), 160))
	}
	appSecret, err := parseLive02Secret(m, d.sessionKey)
	if err != nil {
		return nil, err
	}
	appSign, randomStr := computeVDNCode(appSecret)
	form := url.Values{}
	form.Set("appcommon", buildVDNAppCommon(devAppVersion))
	form.Set("url", liveURL)
	hdr = freshDeviceHeaders(d.identity.headers, "application/x-www-form-urlencoded", "", 0)
	hdr["APPID"] = devAK
	hdr["APPSIGN"] = appSign
	hdr["APPRANDOMSTR"] = randomStr
	status, raw, err = d.doRequest(ctx, http.MethodPost, devVDNGetStream, hdr, []byte(form.Encode()), false)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("VDN HTTP %d: %s", status, truncRunes(string(raw), 160))
	}
	var vm map[string]any
	_ = json.Unmarshal(raw, &vm)
	finalURL, err := parseVDNURL(vm)
	if err != nil {
		return nil, err
	}
	ph := defaultPlaybackHeaders(st.Profile.AndroidID)
	ph["APPRANDOMSTR"] = randomStr
	ph["APPSIGN"] = appSign
	now := time.Now()
	entry := &deviceEntry{
		slug: slug, liveID: liveID, finalURL: finalURL, playbackHeaders: ph,
		androidID: st.Profile.AndroidID, rate: rate, rateName: rateName,
		refreshedAt: now, expiresAt: now.Add(60 * time.Second),
	}
	d.entries[slug] = entry
	d.activeEntries.Store(int32(len(d.entries)))
	return entry, nil
}

func parseLive01(m map[string]any) (string, string, string, error) {
	data, _ := m["data"].(map[string]any)
	var videos []any
	if data != nil {
		if v, ok := data["videoList"].([]any); ok {
			videos = v
		} else if v, ok := data["videos"].([]any); ok {
			videos = v
		}
	}
	if videos == nil {
		return "", "", "", fmt.Errorf("live/v1/01 missing videos")
	}
	var selected, fallback10p, fallback map[string]any
	for _, item := range videos {
		it, ok := item.(map[string]any)
		if !ok {
			continue
		}
		u, ok := it["url"].(string)
		if !ok || u == "" {
			continue
		}
		if fallback == nil {
			fallback = it
		}
		r, _ := it["rate"].(string)
		if r == "36p" {
			selected = it
			break
		}
		if r == "10p" && fallback10p == nil {
			fallback10p = it
		}
	}
	video := selected
	if video == nil {
		video = fallback10p
	}
	if video == nil {
		video = fallback
	}
	if video == nil {
		return "", "", "", fmt.Errorf("live/v1/01 no usable URL")
	}
	u, _ := video["url"].(string)
	rate, _ := video["rate"].(string)
	rateName, _ := video["rateName"].(string)
	return u, rate, rateName, nil
}

func parseLive02Secret(m map[string]any, sessionKey string) (string, error) {
	data, _ := m["data"].(map[string]any)
	enc := ""
	if data != nil {
		if s, ok := data["appSecret"].(string); ok {
			enc = s
		} else if s, ok := data["app_secret"].(string); ok {
			enc = s
		}
	}
	if enc == "" {
		if s, ok := m["data"].(string); ok {
			enc = s
		}
	}
	if enc == "" {
		return "", fmt.Errorf("live/v1/02 missing appSecret")
	}
	return aesGCMDecryptB64(enc, sessionKey)
}

func parseVDNURL(m map[string]any) (string, error) {
	ok := false
	switch s := m["succeed"].(type) {
	case string:
		ok = strings.Trim(s, "\" ") == "1"
	case float64:
		ok = int(s) == 1
	case bool:
		ok = s
	}
	if ok {
		if u, ok := m["url"].(string); ok && u != "" {
			return u, nil
		}
	}
	b, _ := json.Marshal(m)
	return "", fmt.Errorf("VDN did not return final URL: %s", truncRunes(string(b), 300))
}

func (d *deviceResolver) playbackRequestHeaders(ph map[string]string) map[string]string {
	h := map[string]string{}
	for _, k := range []string{"UID", "APPID", "APPRANDOMSTR", "Referer", "User-Agent", "APPSIGN"} {
		if v := strings.TrimSpace(ph[k]); v != "" {
			h[k] = v
		}
	}
	h["Accept"] = "*/*"
	h["Accept-Encoding"] = "identity"
	h["Connection"] = "close"
	return h
}
