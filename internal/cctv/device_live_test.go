package cctv

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDeviceLive(t *testing.T) {
	if os.Getenv("CCTV_DEVICE_LIVE_TEST") == "" {
		t.Skip("set CCTV_DEVICE_LIVE_TEST=1")
	}
	g := NewGateway(0, "", "", 0)
	d := g.dev
	d.statePath = os.Getenv("CCTV_DEVICE_STATE")
	st, _ := loadDeviceState(os.Getenv("CCTV_DEVICE_STATE"))
	t.Logf("xuid computed=%s state=%s", computeXUID(st.Profile), st.XUID)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	slug := os.Getenv("CCTV_TEST_CHANNEL")
	if slug == "" {
		slug = "cctv3"
	}
	raw, base, headers, rate, err := d.Playlist(ctx, slug)
	if err != nil {
		t.Fatalf("device playlist failed: %v", err)
	}
	t.Logf("rate=%s base=%s headers=%v", rate, base, headers)
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	for i, l := range lines {
		if i > 12 {
			break
		}
		t.Logf("PL: %s", l)
	}
	var seg string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			seg = resolveURL(base, l)
			break
		}
	}
	if seg == "" {
		t.Fatal("no segment")
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", seg, nil)
	for k, v := range d.playbackRequestHeaders(headers) {
		req.Header[k] = []string{v}
	}
	t0 := time.Now()
	resp, err := d.mediaClient.Do(req)
	if err != nil {
		t.Fatalf("segment fetch: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	ttfb := time.Since(t0)
	t.Logf("segment status=%d bytes=%d ttfb=%v total=%v", resp.StatusCode, len(body), ttfb, time.Since(t0))
	if resp.StatusCode != 200 || len(body) < 100000 {
		t.Fatalf("bad segment: %d %d", resp.StatusCode, len(body))
	}
}

func TestDeviceGatewayLive(t *testing.T) {
	if os.Getenv("CCTV_DEVICE_LIVE_TEST") == "" {
		t.Skip("set CCTV_DEVICE_LIVE_TEST=1")
	}
	g := NewGateway(0, "", "", 32)
	g.SetMountPath("")
	g.SetDeviceStatePath(os.Getenv("CCTV_DEVICE_STATE"))
	g.dev.statePath = os.Getenv("CCTV_DEVICE_STATE")
	srv := httptest.NewServer(g)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/cctv3.m3u8", nil)
	t0 := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("playlist status=%d dur=%v", resp.StatusCode, time.Since(t0))
	if resp.StatusCode != 200 {
		t.Fatalf("playlist status %d: %s", resp.StatusCode, string(body))
	}
	text := string(body)
	t.Logf("playlist:\n%s", text)
	var seg string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			seg = l
			break
		}
	}
	if seg == "" {
		t.Fatal("no rewritten segment")
	}
	t0 = time.Now()
	req, _ = http.NewRequestWithContext(ctx, "GET", seg, nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("segment status=%d bytes=%d dur=%v cache=%s", resp.StatusCode, len(data), time.Since(t0), resp.Header.Get("X-Cache"))
	if resp.StatusCode != 200 || len(data) < 100000 {
		t.Fatalf("bad segment")
	}
	// second segment: should be prefetched
	segs := []string{}
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			segs = append(segs, l)
		}
	}
	if len(segs) > 1 {
		time.Sleep(300 * time.Millisecond)
		t0 = time.Now()
		req, _ = http.NewRequestWithContext(ctx, "GET", segs[1], nil)
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("segment2 status=%d bytes=%d dur=%v cache=%s", resp.StatusCode, len(data), time.Since(t0), resp.Header.Get("X-Cache"))
	}
}
