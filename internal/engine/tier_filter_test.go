package engine

import (
	"path/filepath"
	"testing"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
)

func TestLinesModeResolutionFilter(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) *config.Config {
		t.Helper()
		writeFile(t, filepath.Join(dir, "config", "config.ini"), body)
		cfg, err := config.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	base := "[Settings]\nopen_filter_resolution = True\nmin_resolution = 1920x1080\nmax_resolution = 3840x2160\nopen_filter_speed = False\n"
	ts := &testSettings{minW: 1920, minH: 1080, maxW: 3840, maxH: 2160}
	hd := &model.Candidate{Width: 1280, Height: 720, Speed: 1}

	cfg := write(base + "output_tier_mode = lines\n")
	if ts.filterFailed(cfg, hd) {
		t.Fatal("lines mode should keep 720p tier instead of applying min_resolution")
	}

	cfg = write(base + "output_tier_mode = off\n")
	if !ts.filterFailed(cfg, hd) {
		t.Fatal("off mode should still enforce min_resolution")
	}

	cfg = write("[Settings]\nopen_filter_resolution = False\nmin_resolution = 1920x1080\nopen_filter_speed = False\noutput_tier_mode = off\n")
	if ts.filterFailed(cfg, hd) {
		t.Fatal("open_filter_resolution=False should disable resolution filtering")
	}
}

func TestCCTVChannelScopedFailure(t *testing.T) {
	if !cctvChannelScopedFailure("upstream unavailable: iretcode=12 应版权方要求，暂停提供直播信号") {
		t.Fatal("copyright restriction should be scoped to one channel")
	}
	if cctvChannelScopedFailure("dial tcp: i/o timeout") {
		t.Fatal("network timeout should still count toward the global breaker")
	}
}

func TestTierLinesFallbackFillsMissingTiers(t *testing.T) {
	items := []*model.Candidate{
		{URL: "a", Tier: TierSD},
		{URL: "b", Tier: TierSD},
		{URL: "c", Tier: TierSD},
		{URL: "d", Tier: TierSD},
	}
	got := pickTierLines(items, 3)
	if len(got) != 3 || got[0].URL != "a" || got[1].URL != "b" || got[2].URL != "c" {
		t.Fatalf("fallback lines wrong: %+v", got)
	}
}
