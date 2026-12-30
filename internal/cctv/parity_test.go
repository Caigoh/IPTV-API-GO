package cctv

import (
	"strings"
	"testing"
)

func TestPlaylistRequestHeadersMatchLegacy(t *testing.T) {
	signed := map[string]string{"UID": "abc123", "User-Agent": "qqlive"}
	h := playlistRequestHeaders("https://hlslive-tx-cdn.ysp.cctv.cn/a.m3u8?x=1", "https://hlslive-tx-cdn.ysp.cctv.cn/a.m3u8?x=1", signed)
	if h["UID"] != "abc123" {
		t.Fatalf("same origin must keep UID: %#v", h)
	}
	if h["Accept"] != "application/vnd.apple.mpegurl,application/json,*/*" {
		t.Fatalf("unexpected Accept: %q", h["Accept"])
	}
	if h["Referer"] != "https://live.cctv.cn/" {
		t.Fatalf("unexpected Referer: %q", h["Referer"])
	}
	cross := playlistRequestHeaders("https://other.example/a.m3u8", "https://origin.example/a.m3u8", signed)
	if _, ok := cross["UID"]; ok {
		t.Fatalf("cross origin must drop UID: %#v", cross)
	}
}

func TestResolveURLKeepsLegacyUrljoinSemantics(t *testing.T) {
	base := "https://tlivecloud-playback-cdn.ysp.cctv.cn/path/ch.m3u8?from=player&svrtime=1&pid=2&cdn=5510"
	got := resolveURL(base, "ch-1.ts")
	if strings.Contains(got, "?") {
		t.Fatalf("relative segment must not inherit playlist query: %s", got)
	}
	if got != "https://tlivecloud-playback-cdn.ysp.cctv.cn/path/ch-1.ts" {
		t.Fatalf("unexpected resolved URL: %s", got)
	}
}

func TestSegmentRequestHeadersDropSignedOnForeignOrigin(t *testing.T) {
	signed := map[string]string{"UID": "abc123"}
	same := segmentRequestHeaders("https://a.ysp.cctv.cn/p.m3u8", "https://a.ysp.cctv.cn/s.ts", signed)
	if same["UID"] != "abc123" {
		t.Fatalf("same origin should keep UID: %#v", same)
	}
	other := segmentRequestHeaders("https://a.ysp.cctv.cn/p.m3u8", "https://cdn.example.com/s.ts", signed)
	if _, ok := other["UID"]; ok {
		t.Fatalf("foreign origin must drop UID: %#v", other)
	}
	if other["Connection"] != "close" || other["Accept-Encoding"] != "identity" {
		t.Fatalf("unexpected generic segment headers: %#v", other)
	}
}

func TestJSONNumberParsesStringAndFloat(t *testing.T) {
	if v, ok := jsonNumber("0"); !ok || v != 0 {
		t.Fatalf("string 0: %v %v", v, ok)
	}
	if v, ok := jsonNumber(float64(12)); !ok || v != 12 {
		t.Fatalf("float 12: %v %v", v, ok)
	}
}
