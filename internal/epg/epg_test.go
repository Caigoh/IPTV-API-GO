package epg

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
)

const sampleXML = `<?xml version="1.0" encoding="UTF-8"?>
<tv generator-info-name="test">
<channel id="c1"><display-name lang="zh">CCTV-1 综合</display-name></channel>
<channel id="c2"><display-name lang="zh">其他台</display-name></channel>
<programme start="20261231120000 +0800" stop="20261231123000 +0800" channel="c1"><title lang="zh">新闻30分</title><desc>测试节目</desc></programme>
<programme start="20261231120000 +0800" stop="20261231123000 +0800" channel="c2"><title>其他节目</title></programme>
</tv>`

func TestBuildFilteredXMLTV(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sampleXML))
	}))
	defer srv.Close()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	os.WriteFile(filepath.Join(dir, "config", "epg.txt"), []byte(srv.URL+"\n"), 0o644)
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	wanted := func(name string) bool { return strings.Contains(name, "CCTV-1") }
	if err := Build(context.Background(), cfg, wanted, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(cfg.EPGPath())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(gz)
	s := string(out)
	if !strings.Contains(s, "CCTV-1 综合") || !strings.Contains(s, "新闻30分") {
		t.Fatalf("wanted content missing:\n%s", s)
	}
	if strings.Contains(s, "其他台") || strings.Contains(s, "其他节目") {
		t.Fatalf("unwanted channel leaked:\n%s", s)
	}
}
