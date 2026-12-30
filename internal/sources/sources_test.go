package sources

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseM3UAndTXT(t *testing.T) {
	m3u := `#EXTM3U http-user-agent="CCTVUA"
#EXTINF:-1 tvg-name="CCTV1" group-title="央视",CCTV-1 综合
#EXTVLCOPT:http-referrer=http://ref.test/
http://a.test/live.m3u8
#EXTINF:-1,CCTV-6
http://b.test/6.m3u8
`
	es := ParseList([]byte(m3u))
	if len(es) != 2 || es[0].Name != "CCTV-1 综合" || es[0].URL != "http://a.test/live.m3u8" {
		t.Fatalf("m3u parsed wrong: %+v", es)
	}
	if es[0].Headers["User-Agent"] != "CCTVUA" || es[0].Headers["Referer"] != "http://ref.test/" {
		t.Fatalf("headers wrong: %+v", es[0].Headers)
	}
	txt := "📺央视频道,#genre#\nCCTV-1,http://x.test/1.m3u8\nCCTV-6,http://x.test/6.m3u8\n"
	es2 := ParseList([]byte(txt))
	if len(es2) != 2 || es2[1].Name != "CCTV-6" {
		t.Fatalf("txt parsed wrong: %+v", es2)
	}
}

func TestTemplateResolverAlias(t *testing.T) {
	dir := t.TempDir()
	tmpl := filepath.Join(dir, "demo.txt")
	alias := filepath.Join(dir, "alias.txt")
	os.WriteFile(tmpl, []byte("📺央视频道,#genre#\nCCTV-1 综合\nCCTV-6 电影\n📡卫视频道,#genre#\n浙江卫视\n"), 0o644)
	os.WriteFile(alias, []byte("CCTV-1 综合,cctv1,re:^CCTV-1(\\s|$)\nCCTV-6 电影,CCTV6\n"), 0o644)
	tp, err := LoadTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	r := LoadAlias(alias)
	r.Bind(tp)
	for in, want := range map[string]string{"cctv1": "CCTV-1 综合", "CCTV6": "CCTV-6 电影", "CCTV-1 HD": "CCTV-1 综合", "浙江卫视": "浙江卫视"} {
		ch := r.Resolve(in)
		if ch == nil || ch.Name != want {
			t.Fatalf("resolve(%q)=%v want %s", in, ch, want)
		}
	}
	if r.Resolve("不存在频道") != nil {
		t.Fatal("unknown channel should not resolve")
	}
}
