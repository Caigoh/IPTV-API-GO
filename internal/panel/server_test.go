package panel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Caigoh/IPTV-API-GO/internal/app"
)

func TestAuthAndState(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	os.WriteFile(filepath.Join(dir, "config", "user_demo.txt"), []byte("📺央视频道,#genre#\nCCTV-1 综合\n"), 0o644)
	t.Setenv("PANEL_PASSWORD", "s3cret")
	a, err := app.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(a)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	client := ts.Client()

	// unauthenticated state must be 401
	resp, _ := client.Get(ts.URL + "/api/state")
	if resp.StatusCode != 401 {
		t.Fatalf("state status=%d", resp.StatusCode)
	}
	resp.Body.Close()

	// login
	body, _ := json.Marshal(map[string]string{"password": "s3cret"})
	resp, err = client.Post(ts.URL+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("login failed: %v %v", err, resp)
	}
	cookies := resp.Cookies()
	resp.Body.Close()
	if len(cookies) == 0 {
		t.Fatal("no session cookie")
	}
	req, _ := http.NewRequest("GET", ts.URL+"/api/state", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("state after login failed: %v %v", err, resp)
	}
	var st map[string]any
	json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if st["version"] != app.Version {
		t.Fatalf("state=%v", st)
	}

	// file read/save API
	req, _ = http.NewRequest("POST", ts.URL+"/api/file", bytes.NewReader([]byte(`{"name":"local.txt","content":"CCTV-1 综合,http://x/1.m3u8\n"}`)))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookies[0])
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("save file failed: %v", err)
	}
	resp.Body.Close()
	saved, _ := os.ReadFile(filepath.Join(dir, "config", "local.txt"))
	if string(saved) != "CCTV-1 综合,http://x/1.m3u8\n" {
		t.Fatalf("saved=%q", saved)
	}
}
