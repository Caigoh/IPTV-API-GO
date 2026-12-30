package cctv

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEmbeddedServiceMountAndOverview(t *testing.T) {
	svc := NewService(0, "", "", 8, nil)
	svc.SetMountPath("/ysp")
	svc.SetPublicURL("http://192.0.2.10:21029")
	_ = svc.Start(context.Background())
	defer svc.Close()

	mux := http.NewServeMux()
	mux.Handle("/ysp/", http.StripPrefix("/ysp", svc.Handler()))
	mux.HandleFunc("/ysp", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/ysp/", 302) })

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/ysp/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "http://192.0.2.10:21029/ysp/all.m3u") {
		t.Fatalf("root: code=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/ysp/health", nil))
	if rec.Code != 200 {
		t.Fatalf("health code=%d", rec.Code)
	}
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil || health["ok"] != true {
		t.Fatalf("health json: %v %s", err, rec.Body.String())
	}
	ov := svc.Overview()
	if ov["reachable"] != true || ov["public_base"] != "http://192.0.2.10:21029/ysp" {
		t.Fatalf("overview: %#v", ov)
	}
	chs := ov["diag"].(map[string]any)["channels"].([]map[string]any)
	if len(chs) != len(Catalog) {
		t.Fatalf("channels=%d", len(chs))
	}
	if chs[0]["status"] != "idle" || chs[0]["playlist_url"] != "http://192.0.2.10:21029/ysp/"+chs[0]["slug"].(string)+".m3u8" {
		t.Fatalf("channel0: %#v", chs[0])
	}
	// unknown slug is a 400-level invalid check
	if _, valid := svc.Check("nope"); valid {
		t.Fatal("unknown slug should be invalid")
	}
}

func TestRetryBackoffAfterFailure(t *testing.T) {
	g := NewGateway(0, "", "", 4)
	ch := FindChannel("cctv1")
	st := g.states[ch.Slug]
	st.mu.Lock()
	st.lastErr = "播放列表 HTTP 403"
	st.failCount = 1
	st.retryAt = time.Now().Add(5 * time.Second)
	st.mu.Unlock()
	start := time.Now()
	_, _, err := g.getPlaylist(context.Background(), st)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected cached error, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("backoff did not avoid upstream call")
	}
}
