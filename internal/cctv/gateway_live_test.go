package cctv

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLiveGateway(t *testing.T) {
	if os.Getenv("CCTV_LIVE") != "1" {
		t.Skip("set CCTV_LIVE=1 to run live gateway test")
	}
	gw := NewGateway(8768, "", "", 32)
	srv := httptest.NewServer(gw)
	defer srv.Close()
	client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: nil}}

	// all.m3u
	resp, err := client.Get(srv.URL + "/all.m3u")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "/cctv1.m3u8") {
		t.Fatalf("all.m3u missing cctv1: %s", string(body)[:min(200, len(body))])
	}
	t.Logf("all.m3u lines=%d", strings.Count(string(body), "\n"))

	// channel playlist
	resp, err = client.Get(srv.URL + "/cctv1.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	pl, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("playlist status=%d body=%s", resp.StatusCode, string(pl))
	}
	lines := strings.Split(string(pl), "\n")
	var seg string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			seg = l
			break
		}
	}
	if seg == "" {
		t.Fatalf("no segment in playlist: %s", string(pl))
	}
	u, err := url.Parse(seg)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("playlist ok (%d bytes), first segment path=%s host=%s", len(pl), u.Path, u.Host)

	// full segment through local proxy
	segLocal := srv.URL + "/proxy.ts?" + u.RawQuery
	start := time.Now()
	resp, err = client.Get(segLocal)
	if err != nil {
		t.Fatal(err)
	}
	segData, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(segData) < 188 {
		t.Fatalf("segment status=%d len=%d body=%s", resp.StatusCode, len(segData), string(segData[:min(200, len(segData))]))
	}
	t.Logf("segment full ok: %d bytes, %dms, X-Cache=%s, type=%s", len(segData), time.Since(start).Milliseconds(), resp.Header.Get("X-Cache"), resp.Header.Get("Content-Type"))

	// range request should hit RAM cache
	req, _ := http.NewRequest("GET", segLocal, nil)
	req.Header.Set("Range", "bytes=0-131071")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rd, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 206 || len(rd) != 131072 {
		t.Fatalf("range status=%d len=%d", resp.StatusCode, len(rd))
	}
	t.Logf("range ok: %d bytes, X-Cache=%s", len(rd), resp.Header.Get("X-Cache"))

	// health + diag
	resp, _ = client.Get(srv.URL + "/health")
	var h map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&h)
	resp.Body.Close()
	if h["ok"] != true {
		t.Fatalf("health not ok: %v", h)
	}
	resp, _ = client.Get(srv.URL + "/diag")
	d, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(d), "分片内存缓存:") || !strings.Contains(string(d), "cctv1 (") {
		t.Fatalf("diag malformed: %s", string(d))
	}
	t.Logf("health=%v diag_len=%d", h["version"], len(d))

	// panel-style Check via Service needs real port; verify gateway state directly
	st := gw.states["cctv1"]
	st.mu.Lock()
	ok := !st.lastOK.IsZero()
	st.mu.Unlock()
	if !ok {
		t.Fatal("state lastOK not set")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
