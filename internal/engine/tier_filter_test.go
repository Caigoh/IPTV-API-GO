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

func TestBuildLineBucketsSplitsUnknownTierWithSharedBackups(t *testing.T) {
	c := func(url, tier string) *model.Candidate {
		return &model.Candidate{URL: url, Tier: tier}
	}
	items := []*model.Candidate{
		c("sd0", TierSD), c("sd1", TierSD), c("sd2", TierSD),
		c("sd3", TierSD), c("sd4", TierSD),
	}
	buckets := buildLineBuckets(items)
	if len(buckets) != 3 {
		t.Fatalf("want 3 buckets, got %d", len(buckets))
	}
	if buckets[0].Tier != TierUHD || buckets[1].Tier != TierHD || buckets[2].Tier != TierSD {
		t.Fatalf("unexpected tier order: %+v", buckets)
	}
	primaries := map[string]bool{}
	for _, b := range buckets {
		primaries[b.Candidates[0].URL] = true
		if len(b.Candidates) != 5 {
			t.Fatalf("pool %s should keep all 5 same-tier backups, got %d", b.Tier, len(b.Candidates))
		}
	}
	if len(primaries) != 3 {
		t.Fatalf("split lines must have distinct primaries: %+v", primaries)
	}
	if buckets[0].Candidates[0].URL != "sd0" || buckets[1].Candidates[0].URL != "sd1" || buckets[2].Candidates[0].URL != "sd2" {
		t.Fatalf("primaries should follow original quality order: %s %s %s", buckets[0].Candidates[0].URL, buckets[1].Candidates[0].URL, buckets[2].Candidates[0].URL)
	}
}

func TestBuildLineBucketsMixesExplicitAndSplit(t *testing.T) {
	c := func(url, tier string) *model.Candidate {
		return &model.Candidate{URL: url, Tier: tier}
	}
	items := []*model.Candidate{
		c("u0", TierUHD), c("u1", TierUHD), c("h0", TierHD),
	}
	buckets := buildLineBuckets(items)
	if len(buckets) != 3 {
		t.Fatalf("want 3 buckets, got %d", len(buckets))
	}
	if buckets[0].Tier != TierUHD || buckets[0].Candidates[0].URL != "u0" || len(buckets[0].Candidates) != 2 {
		t.Fatalf("uhd bucket wrong: %+v", buckets[0])
	}
	if buckets[1].Tier != TierHD || buckets[1].Candidates[0].URL != "h0" {
		t.Fatalf("hd bucket wrong: %+v", buckets[1])
	}
	if buckets[2].Tier != TierSD || buckets[2].Candidates[0].URL != "u1" || len(buckets[2].Candidates) != 2 {
		t.Fatalf("sd split bucket should carry uhd backup pool: %+v", buckets[2])
	}
}
