package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunWithWhitelistOnly(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "config", "config.ini"),
		"[Settings]\nopen_epg = False\nopen_local = False\nopen_subscribe = False\nopen_history = False\nopen_update_time = True\npublic_url = http://router.test:21029\noutput_urls_limit = 2\noutput_tier_mode = off\nspeed_test_limit = 0\nopen_m3u_result = True\n")
	writeFile(t, filepath.Join(dir, "config", "user_demo.txt"),
		"📺央视频道,#genre#\nCCTV-1 综合\nCCTV-6 电影\n📡卫视频道,#genre#\n浙江卫视\n")
	writeFile(t, filepath.Join(dir, "config", "whitelist.txt"),
		"CCTV-1 综合,http://wl.test/1a.m3u8\nCCTV-1 综合,http://wl.test/1b.m3u8\nCCTV-1 综合,http://wl.test/1c.m3u8\nCCTV-6 电影,http://wl.test/6.m3u8\n")
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng := New(cfg, func(string, ...any) {}, func(string, ...any) {})
	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Channels != 2 || rep.URLs != 3 || rep.Groups != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	txt, _ := os.ReadFile(cfg.FinalTXTPath())
	s := string(txt)
	for _, want := range []string{"🕘️更新时间,#genre#", "📺央视频道,#genre#", "CCTV-1 综合,http://wl.test/1a.m3u8", "CCTV-6 电影,http://wl.test/6.m3u8"} {
		if !strings.Contains(s, want) {
			t.Fatalf("txt missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "1c.m3u8") {
		t.Fatalf("output_urls_limit not enforced:\n%s", s)
	}
	if strings.Contains(s, "浙江卫视") {
		t.Fatalf("empty channel should be omitted:\n%s", s)
	}
	m3u, _ := os.ReadFile(cfg.FinalM3UPath())
	m := string(m3u)
	if !strings.HasPrefix(m, "#EXTM3U x-tvg-url=\"http://router.test:21029/epg/epg.gz\"") {
		t.Fatalf("m3u header wrong: %s", m[:80])
	}
	if !strings.Contains(m, `group-title="📺央视频道"`) {
		t.Fatalf("m3u group wrong:\n%s", m)
	}
}

func TestTierOutputModes(t *testing.T) {
	for _, mode := range []string{"suffix", "group"} {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "config", "config.ini"),
			"[Settings]\nopen_epg = False\nopen_local = False\nopen_subscribe = False\nopen_history = False\nopen_speed_test = False\noutput_tier_mode = "+mode+"\n")
		writeFile(t, filepath.Join(dir, "config", "user_demo.txt"), "央视,#genre#\nCCTV-1\n")
		writeFile(t, filepath.Join(dir, "config", "whitelist.txt"),
			"CCTV-1,http://wl.test/uhd-1080p.m3u8\nCCTV-1,http://wl.test/hd-720p.m3u8\n")
		cfg, err := config.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		eng := New(cfg, func(string, ...any) {}, func(string, ...any) {})
		if _, err := eng.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		txt, _ := os.ReadFile(cfg.FinalTXTPath())
		s := string(txt)
		if mode == "suffix" {
			if !strings.Contains(s, "CCTV-1 [超清],http://wl.test/uhd-1080p.m3u8") ||
				!strings.Contains(s, "CCTV-1 [高清],http://wl.test/hd-720p.m3u8") {
				t.Fatalf("suffix output wrong:\n%s", s)
			}
		} else {
			if !strings.Contains(s, "央视·超清,#genre#") || !strings.Contains(s, "央视·高清,#genre#") {
				t.Fatalf("group output wrong:\n%s", s)
			}
		}
		m3u, _ := os.ReadFile(cfg.FinalM3UPath())
		if !strings.Contains(string(m3u), `tvg-id="CCTV-1"`) {
			t.Fatalf("EPG id should stay original:\n%s", m3u)
		}
	}
}

func TestTierLinesMode(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "config", "config.ini"),
		"[Settings]\nopen_epg = False\nopen_local = False\nopen_subscribe = False\nopen_history = False\nopen_speed_test = False\noutput_tier_mode = lines\noutput_urls_limit = 10\n")
	writeFile(t, filepath.Join(dir, "config", "user_demo.txt"), "央视,#genre#\nCCTV-1\n")
	writeFile(t, filepath.Join(dir, "config", "whitelist.txt"),
		"CCTV-1,http://wl.test/uhd-a-1080p.m3u8\nCCTV-1,http://wl.test/uhd-b-1080p.m3u8\nCCTV-1,http://wl.test/hd-720p.m3u8\nCCTV-1,http://wl.test/sd-480p.m3u8\n")
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng := New(cfg, func(string, ...any) {}, func(string, ...any) {})
	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Channels != 1 || rep.URLs != 3 {
		t.Fatalf("expected one channel with 3 tier lines, got %+v", rep)
	}
	txt, _ := os.ReadFile(cfg.FinalTXTPath())
	s := string(txt)
	iUhd := strings.Index(s, "CCTV-1,http://wl.test/uhd-a-1080p.m3u8")
	iHd := strings.Index(s, "CCTV-1,http://wl.test/hd-720p.m3u8")
	iSd := strings.Index(s, "CCTV-1,http://wl.test/sd-480p.m3u8")
	if iUhd < 0 || iHd < 0 || iSd < 0 || !(iUhd < iHd && iHd < iSd) {
		t.Fatalf("tier lines missing or out of order:\n%s", s)
	}
	if strings.Contains(s, "uhd-b-1080p") {
		t.Fatalf("lines mode should keep only the best line per tier:\n%s", s)
	}
	if strings.Contains(s, "CCTV-1 [超清]") || strings.Count(s, "CCTV-1,") != 3 {
		t.Fatalf("lines mode should keep one channel name with 3 lines:\n%s", s)
	}
	m3u, _ := os.ReadFile(cfg.FinalM3UPath())
	m := string(m3u)
	if strings.Contains(m, "CCTV-1 [") || strings.Count(m, ",CCTV-1\n") != 3 {
		t.Fatalf("m3u lines mode wrong:\n%s", m)
	}
}
