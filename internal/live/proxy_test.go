package live

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProxyPlaylistUsesPublicBase(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/live.m3u8" {
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\nseg1.ts\n"))
			return
		}
		_, _ = w.Write([]byte("OK"))
	}))
	defer up.Close()
	man := NewManifest("http://router.test:21029")
	man.Channels["cctv-3"] = &Channel{Name: "CCTV-3", Tiers: map[string][]Candidate{
		"uhd": {{URL: up.URL + "/live.m3u8"}},
	}}
	path := filepath.Join(t.TempDir(), "live.json")
	if err := man.Save(path); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(path, "")
	// Internal loopback request must still emit public host URLs for the TV.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/live/cctv-3/uhd.m3u8", nil)
	rec := httptest.NewRecorder()
	mgr.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "http://router.test:21029/live/seg?") {
		t.Fatalf("playlist should use public base, got: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "127.0.0.1") {
		t.Fatalf("playlist leaked loopback host: %s", rec.Body.String())
	}
}

func TestProxyPlaylistAndPlaylistFailover(t *testing.T) {
	var failPrimary atomic.Bool
	up1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failPrimary.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/live.m3u8":
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\nseg1.ts\n"))
		case "/seg1.ts":
			_, _ = w.Write([]byte("ONE"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer up1.Close()
	up2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\nseg2.ts\n"))
		case "/seg2.ts":
			_, _ = w.Write([]byte("TWO"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer up2.Close()

	man := NewManifest("")
	man.Channels["cctv-1"] = &Channel{Name: "CCTV-1", Tiers: map[string][]Candidate{
		"uhd": {{URL: up1.URL + "/live.m3u8"}, {URL: up2.URL + "/live.m3u8"}},
	}}
	path := filepath.Join(t.TempDir(), "live.json")
	if err := man.Save(path); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(path, "")

	rec := httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://router.test/live/cctv-1/uhd.m3u8", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("playlist status %d: %s", rec.Code, rec.Body.String())
	}
	pl := rec.Body.String()
	segURL := ""
	for _, line := range strings.Split(pl, "\n") {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			segURL = strings.TrimSpace(line)
		}
	}
	if !strings.Contains(segURL, "/live/seg?k=cctv-1&t=uhd&c=0&u=") {
		t.Fatalf("segment not proxied: %s", pl)
	}
	u, err := url.Parse(segURL)
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u.RequestURI(), nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ONE" {
		t.Fatalf("primary segment got %d %q", rec.Code, rec.Body.String())
	}

	failPrimary.Store(true)
	rec = httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://router.test/live/cctv-1/uhd.m3u8", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "c=1&u=") {
		t.Fatalf("backup playlist failover wrong (%d): %s", rec.Code, rec.Body.String())
	}
}

func TestProxySegmentSameTierFailover(t *testing.T) {
	var primarySegDown atomic.Bool
	primarySegDown.Store(true)
	up1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\nseg1.ts\n"))
		case "/seg1.ts":
			if primarySegDown.Load() {
				http.Error(w, "segment down", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte("BAD"))
		}
	}))
	defer up1.Close()
	up2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\nseg2a.ts\n#EXTINF:4,\nseg2b.ts\n"))
		case "/seg2a.ts":
			_, _ = w.Write([]byte("OLD"))
		case "/seg2b.ts":
			_, _ = w.Write([]byte("TWO"))
		}
	}))
	defer up2.Close()

	man := NewManifest("")
	man.Channels["cctv-3"] = &Channel{Name: "CCTV-3", Tiers: map[string][]Candidate{
		"hd": {{URL: up1.URL + "/live.m3u8"}, {URL: up2.URL + "/live.m3u8"}},
	}}
	path := filepath.Join(t.TempDir(), "live.json")
	if err := man.Save(path); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(path, "")

	rec := httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://router.test/live/cctv-3/hd.m3u8", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("playlist status %d", rec.Code)
	}
	pl := rec.Body.String()
	var segURL string
	for _, line := range strings.Split(pl, "\n") {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			segURL = strings.TrimSpace(line)
			break
		}
	}
	if segURL == "" {
		t.Fatalf("no segment url in %s", pl)
	}
	u, _ := url.Parse(segURL)
	rec = httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u.RequestURI(), nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "TWO" {
		t.Fatalf("segment failover got %d %q", rec.Code, rec.Body.String())
	}
	if got := mgr.activeIndex("cctv-3|hd"); got != 1 {
		t.Fatalf("active candidate should move to backup 1, got %d", got)
	}
}

func TestPickVariantByTier(t *testing.T) {
	u, _ := url.Parse("http://up.test/master.m3u8")
	text := "#EXTM3U\n#EXT-X-STREAM-INF:RESOLUTION=3840x2160\nuhd.m3u8\n#EXT-X-STREAM-INF:RESOLUTION=1280x720\nhd.m3u8\n#EXT-X-STREAM-INF:RESOLUTION=640x360\nsd.m3u8\n"
	if got, _ := pickVariant(u, text, "uhd"); got != "http://up.test/uhd.m3u8" {
		t.Fatalf("uhd got %s", got)
	}
	if got, _ := pickVariant(u, text, "sd"); got != "http://up.test/sd.m3u8" {
		t.Fatalf("sd got %s", got)
	}
	if got, _ := pickVariant(u, text, "hd"); got != "http://up.test/hd.m3u8" {
		t.Fatalf("hd got %s", got)
	}
}

func TestProxyRejectsUnsignedOrTamperedResource(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("X")) }))
	defer up.Close()
	man := NewManifest("http://router.test:21029")
	man.Channels["cctv-3"] = &Channel{Name: "CCTV-3", Tiers: map[string][]Candidate{
		"uhd": {{URL: up.URL + "/live.m3u8"}},
	}}
	path := filepath.Join(t.TempDir(), "live.json")
	if err := man.Save(path); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(path, "")
	seg := proxyResourceURL("http://router.test:21029", "seg", "cctv-3", "uhd", 0, "http://router.test/ok", man.Secret)
	// Signed URL for a different upstream must not validate with tampered u.
	u, _ := url.Parse(seg)
	q := u.Query()
	q.Set("u", base64.RawURLEncoding.EncodeToString([]byte("http://169.254.169.254/latest")))
	u.RawQuery = q.Encode()
	rec := httptest.NewRecorder()
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u.RequestURI(), nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("tampered resource should be 403, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	evil := base64.RawURLEncoding.EncodeToString([]byte("http://169.254.169.254/latest"))
	mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://router.test/live/seg?k=cctv-3&t=uhd&c=0&u="+evil, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unsigned resource should be 403, got %d", rec.Code)
	}
}
