package cctv

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func (d *deviceResolver) appStartLocked(ctx context.Context, st *deviceState, id *deviceIdentity) error {
	var lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt-1) * time.Second):
			}
		}
		tokenTime := nowMillis()
		xfp, ts := computeFingerprint(id.xuid, tokenTime)
		id.xfp, id.ts = xfp, ts
		id.headers["X-Fingerprint"] = xfp
		value := buildReportCommonValue(id.profile, id.xuid, devAppChannel, devAppVersion, "", nowMillis())
		body := map[string]any{"key": "app_start_d1", "value": value}
		payload := compactJSONBytes(body, true)
		headers := freshDeviceHeaders(id.headers, "application/json", "application/json", ts)
		headers["UID"] = ""
		if err := d.paceControlLocked(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, devAPIStart, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		for k, v := range headers {
			req.Header[k] = []string{v}
		}
		resp, err := d.client.Do(req)
		d.lastControlAt = time.Now()
		if err != nil {
			lastErr = err
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Encoding")), "gzip") {
			if zr, e := gzip.NewReader(bytes.NewReader(raw)); e == nil {
				if b, e2 := io.ReadAll(io.LimitReader(zr, 2<<20)); e2 == nil {
					raw = b
				}
				zr.Close()
			}
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				enc := ""
				switch data := m["data"].(type) {
				case string:
					enc = data
				case map[string]any:
					if s, ok := data["key"].(string); ok {
						enc = s
					}
				}
				if enc != "" {
					key := xfp
					if len(key) > 32 {
						key = key[:32]
					}
					plain, e := aesGCMDecryptB64(enc, key)
					if e == nil && plain != "" {
						d.sessionKey = plain
						return nil
					}
					lastErr = fmt.Errorf("app/start decrypt failed: %v", e)
					continue
				}
			}
			lastErr = fmt.Errorf("app/start response missing encrypted session key")
			continue
		}
		lastErr = fmt.Errorf("app/start HTTP %d: %s", resp.StatusCode, truncRunes(string(raw), 200))
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("app/start failed")
	}
	return lastErr
}

func parseResultCode(v any) (int, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return 0, false
	}
	for _, key := range []string{"result", "code", "errCode", "errcode", "ret"} {
		if raw, exists := m[key]; exists {
			switch n := raw.(type) {
			case bool:
				continue
			case float64:
				return int(n), true
			case string:
				var i int
				if _, err := fmt.Sscanf(strings.TrimSpace(n), "%d", &i); err == nil {
					return i, true
				}
			}
		}
	}
	for _, key := range []string{"data", "error", "response"} {
		if raw, exists := m[key]; exists {
			if code, ok := parseResultCode(raw); ok {
				return code, true
			}
		}
	}
	return 0, false
}

func extractGUID(v any) string {
	if m, ok := v.(map[string]any); ok {
		if data, ok := m["data"].(map[string]any); ok {
			if g, ok := data["guid"].(string); ok {
				return g
			}
		}
	}
	return ""
}

func (d *deviceResolver) cloudRegistrationLocked(ctx context.Context, st *deviceState, id *deviceIdentity) (string, error) {
	encID, err := rsaEncryptDeviceID(id.xuid)
	if err != nil {
		return "", err
	}
	body := map[string]any{"device_name": devAppName, "device_id": encID}
	hdr := func() map[string]string {
		return freshDeviceHeaders(id.headers, "application/json", "application/json", 0)
	}
	// Cloud APIs may answer HTTP 400 with a JSON business result (2/601 means
	// "register first"), so parse the body instead of rejecting the status.
	getGUID := func() (string, int, error) {
		_, raw, m, err := d.postJSONLocked(ctx, devCloudGet, hdr(), body)
		if err != nil {
			return "", 0, err
		}
		if m == nil {
			return "", 0, fmt.Errorf("cloud_get invalid JSON: %s", truncRunes(string(raw), 120))
		}
		code, _ := parseResultCode(m)
		return extractGUID(m), code, nil
	}
	guid, code, err := getGUID()
	if err != nil {
		return "", err
	}
	if code == 0 && guid != "" {
		return guid, nil
	}
	if code != 0 && code != 601 && code != 2 {
		return "", nil
	}
	lastCode := code
	for i := 0; i < 2; i++ {
		_, raw, m, err := d.postJSONLocked(ctx, devCloudRegister, hdr(), body)
		if err != nil {
			return "", err
		}
		if m == nil {
			return "", fmt.Errorf("cloud_register invalid JSON: %s", truncRunes(string(raw), 120))
		}
		lastCode, _ = parseResultCode(m)
		if g := extractGUID(m); g != "" {
			return g, nil
		}
		if lastCode != 695 {
			break
		}
	}
	if lastCode == 0 || lastCode == 694 || lastCode == 2 {
		if g, _, err := getGUID(); err == nil && g != "" {
			return g, nil
		}
	}
	return "", nil
}

func (d *deviceResolver) heartbeatLocked(ctx context.Context, st *deviceState, id *deviceIdentity, cloudGUID string) error {
	value := buildReportCommonValue(id.profile, id.xuid, devAppChannel, devAppVersion, "", nowMillis())
	value["network_type"] = "WiFi"
	value["guid"] = cloudGUID
	value["other"] = ""
	body := map[string]any{"key": "app_heartbeat", "value": value}
	headers := freshDeviceHeaders(id.headers, "application/json", "application/json", 0)
	status, raw, m, err := d.postJSONLocked(ctx, devReportSingle, headers, body)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("heartbeat HTTP %d: %s", status, truncRunes(string(raw), 120))
	}
	if code, ok := parseResultCode(m); ok && code != 0 {
		return fmt.Errorf("heartbeat rejected code=%d", code)
	}
	return nil
}
