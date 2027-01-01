package engine

import (
	"context"
	"testing"

	"github.com/Caigoh/IPTV-API-GO/internal/config"

	"github.com/Caigoh/IPTV-API-GO/internal/model"
)

func TestCCTVSlugFromURL(t *testing.T) {
	cases := map[string]string{
		"http://192.0.2.10:21029/ysp/cctv1.m3u8":  "cctv1",
		"http://192.0.2.10:8768/cctv5p.m3u8":      "cctv5p",
		"http://example.com/cctv1.m3u8":           "",
		"http://192.0.2.10:21029/ysp/all.m3u8":    "",
		"http://192.0.2.10:8768/notachannel.m3u8": "",
	}
	for in, want := range cases {
		if got := cctvSlugFromURL(in); got != want {
			t.Errorf("cctvSlugFromURL(%q)=%q want %q", in, got, want)
		}
	}
}

func TestFinalizeResultsIPAndOriginPreference(t *testing.T) {
	ts := &testSettings{ipvPref: []string{"ipv4", "ipv6"}}
	list := []*model.Candidate{
		{URL: "v6a", Source: "local", IPvType: "ipv6"},
		{URL: "v4a", Source: "local", IPvType: "ipv4"},
		{URL: "v4s", Source: "subscribe", IPvType: "ipv4"},
		{URL: "cctv", Source: "cctv", CCTVSlug: "cctv1"},
		{URL: "wl", Source: "whitelist", Whitelist: true},
	}
	out := finalizeResults(list, ts)
	if len(out) != 5 || out[0].URL != "cctv" || out[1].URL != "wl" {
		t.Fatalf("special entries not first: %#v", out)
	}
	// normal: ipv4 bucket first (v4a, v4s), then ipv6 bucket (v6a)
	if out[2].URL != "v4a" || out[3].URL != "v4s" || out[4].URL != "v6a" {
		t.Fatalf("ip preference order wrong: %v %v %v", out[2].URL, out[3].URL, out[4].URL)
	}

	ts2 := &testSettings{originPref: []string{"subscribe", "local"}}
	out2 := finalizeResults(list, ts2)
	if out2[2].URL != "v4s" {
		t.Fatalf("origin preference order wrong: %v", out2[2].URL)
	}
}

func TestFinalizeDropsNonPreferredIP(t *testing.T) {
	ts := &testSettings{ipvPref: []string{"ipv4"}}
	list := []*model.Candidate{
		{URL: "v6", Source: "local", IPvType: "ipv6"},
		{URL: "v4", Source: "local", IPvType: "ipv4"},
	}
	out := finalizeResults(list, ts)
	if len(out) != 1 || out[0].URL != "v4" {
		t.Fatalf("expected only ipv4, got %#v", out)
	}
}

func TestTestChannelFiltersIPProtocol(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Values["open_speed_test"] = "False"
	cfg.Values["ipv_type"] = "ipv4"
	cfg.Values["output_urls_limit"] = "10"
	ch := &model.Channel{Name: "测试", Candidates: []*model.Candidate{
		{URL: "http://[::1]:9/v6.m3u8", Source: "local"},
		{URL: "http://127.0.0.1:9/v4.m3u8", Source: "local"},
		{URL: "http://[2001:db8::1]:9/v6b.m3u8", Source: "subscribe"},
		{URL: "http://192.0.2.11:9/v4b.m3u8", Source: "subscribe"},
	}}
	ts := &testSettings{sortBy: "speed", ipvFilter: "ipv4", quickTarget: 10, cctvSem: make(chan struct{}, 2)}
	New(cfg, nil, nil).testChannel(context.Background(), cfg, ch, ts)
	if len(ch.Results) != 2 {
		t.Fatalf("expected 2 ipv4 results, got %d", len(ch.Results))
	}
	for _, c := range ch.Results {
		if c.IPvType != "ipv4" {
			t.Fatalf("non-ipv4 candidate kept: %s (%s)", c.URL, c.IPvType)
		}
	}
}

func TestWhitelistFirstCanBeDisabled(t *testing.T) {
	ts := &testSettings{whitelistFirst: false, whitelistFirstSet: true, sortBy: "speed"}
	list := []*model.Candidate{
		{URL: "cctv", Source: "cctv", Speed: 1.0},
		{URL: "fast", Source: "subscribe", Speed: 5.0},
		{URL: "wl", Source: "whitelist", Whitelist: true, Speed: 2.0},
	}
	sortCandidates(list, ts.sortBy, ts.whitelistFirstEnabled())
	out := finalizeResults(list, ts)
	if len(out) != 3 || out[0].URL != "fast" || out[1].URL != "wl" || out[2].URL != "cctv" {
		t.Fatalf("whitelist_first=false must rank by speed: %#v", out)
	}
}
