package engine

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
	"github.com/Caigoh/IPTV-API-GO/internal/probe"
)

type testSettings struct {
	opt               probe.Options
	quickTarget       int
	full              bool
	speedTest         bool
	sortBy            string
	ipvFilter         string
	ipvPref           []string
	originPref        []string
	openSupply        bool
	filterHost        bool
	wantTiers         bool
	linesCap          int
	whitelistFirst    bool
	whitelistFirstSet bool
	minW, minH        int
	maxW, maxH        int
	hostMu            sync.Mutex
	hostCache         map[string]probe.Result
	cctvSem           chan struct{}
	probeSem          chan struct{}
}

func workersFor(cfg *config.Config) int {
	switch strings.ToLower(strings.TrimSpace(cfg.Get("performance_mode"))) {
	case "powersave":
		return 12
	case "fast":
		return 32
	case "balance", "balanced":
		return 20
	default:
		return 20
	}
}

func (r *testSettings) inIPVPreference(ipv string) bool {
	if len(r.ipvPref) == 0 {
		return true
	}
	for _, p := range r.ipvPref {
		if p == ipv {
			return true
		}
	}
	return false
}

func (e *Engine) runCCTVCheck(slug string) (bool, string) {
	if e.cctvCheck == nil {
		return true, ""
	}
	e.cctvMu.Lock()
	if e.cctvFails >= 3 {
		e.cctvMu.Unlock()
		return false, "上游临时受限，已跳过本次剩余检测"
	}
	e.cctvMu.Unlock()
	e.cctvSem <- struct{}{}
	defer func() { <-e.cctvSem }()
	// Re-check after waiting for a slot: queued goroutines may have passed the
	// first check before earlier failures tripped the breaker.
	e.cctvMu.Lock()
	if e.cctvFails >= 3 {
		e.cctvMu.Unlock()
		return false, "上游临时受限，已跳过本次剩余检测"
	}
	e.cctvMu.Unlock()
	ok, msg := e.cctvCheck(slug)
	e.cctvMu.Lock()
	if ok {
		e.cctvFails = 0
	} else if !cctvChannelScopedFailure(msg) {
		e.cctvFails++
	}
	e.cctvMu.Unlock()
	return ok, msg
}

// cctvChannelScopedFailure reports per-channel upstream restrictions (for
// example copyright blocks or a single bad segment) that should not trip the
// circuit breaker and suppress every other channel's gateway line.
func cctvChannelScopedFailure(msg string) bool {
	for _, sub := range []string{"iretcode=", "应版权方", "分片过小", "播放列表中没有分片地址", "未知频道"} {
		if strings.Contains(msg, sub) {
			return true
		}
	}
	return false
}

func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func (ts *testSettings) probeHost(ctx context.Context, c *model.Candidate) probe.Result {
	if !ts.filterHost {
		return probe.Test(ctx, c.URL, c.Headers, ts.opt)
	}
	host := hostOf(c.URL)
	if host != "" {
		ts.hostMu.Lock()
		if res, ok := ts.hostCache[host]; ok {
			ts.hostMu.Unlock()
			return res
		}
		ts.hostMu.Unlock()
	}
	res := probe.Test(ctx, c.URL, c.Headers, ts.opt)
	if host != "" {
		ts.hostMu.Lock()
		ts.hostCache[host] = res
		ts.hostMu.Unlock()
	}
	return res
}

func finalizeResults(list []*model.Candidate, ts *testSettings) []*model.Candidate {
	var special, normal, supply []*model.Candidate
	for _, c := range list {
		switch {
		case ts.whitelistFirstEnabled() && (c.Whitelist || c.Source == "cctv"):
			special = append(special, c)
		case c.Supply:
			supply = append(supply, c)
		default:
			normal = append(normal, c)
		}
	}
	out := make([]*model.Candidate, 0, len(list))
	out = append(out, special...)
	appendBucket := func(items []*model.Candidate) {
		if len(items) == 0 {
			return
		}
		if len(ts.originPref) == 0 && len(ts.ipvPref) == 0 {
			out = append(out, items...)
			return
		}
		origins := ts.originPref
		if len(origins) == 0 {
			origins = []string{""}
		}
		ipvs := ts.ipvPref
		if len(ipvs) == 0 {
			ipvs = []string{""}
		}
		for _, origin := range origins {
			for _, ipv := range ipvs {
				for _, c := range items {
					if origin != "" && c.Source != origin {
						continue
					}
					if ipv != "" && c.IPvType != ipv {
						continue
					}
					out = append(out, c)
				}
			}
		}
	}
	// Whitelist-style origins are retained regardless of preference filters,
	// except normal IPv filtering is already applied by bucket selection.
	appendBucket(normal)
	appendBucket(supply)
	return out
}

func (ts *testSettings) whitelistFirstEnabled() bool {
	if ts == nil {
		return true
	}
	return !ts.whitelistFirstSet || ts.whitelistFirst
}

func sortCandidates(list []*model.Candidate, sortBy string, whitelistFirst bool) {
	keys := strings.Split(sortBy, ",")
	rank := func(c *model.Candidate) int {
		if whitelistFirst && (c.Whitelist || c.Source == "cctv") {
			return 0
		}
		if c.Supply {
			return 2
		}
		return 1
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		for _, raw := range keys {
			switch strings.TrimSpace(raw) {
			case "speed":
				if a.Speed != b.Speed {
					return a.Speed > b.Speed
				}
			case "resolution":
				aa := a.Width * a.Height
				bb := b.Width * b.Height
				if aa != bb {
					return aa > bb
				}
			case "delay":
				if a.LatencyMs != b.LatencyMs {
					return a.LatencyMs < b.LatencyMs
				}
			}
		}
		return a.LatencyMs < b.LatencyMs
	})
}

func (ts *testSettings) filterFailed(cfg *config.Config, c *model.Candidate) bool {
	filterFailed := false
	if cfg.Bool("open_filter_resolution") && c.Width > 0 && c.Height > 0 {
		// lines mode deliberately keeps one line per quality tier, so the
		// global minimum resolution lower bound would collapse every channel
		// to 1080p-only. Max resolution and speed filters still apply.
		if tierMode(cfg) != "lines" && ts.minW > 0 && ts.minH > 0 && (c.Width < ts.minW || c.Height < ts.minH) {
			filterFailed = true
		}
		if ts.maxW > 0 && ts.maxH > 0 && (c.Width > ts.maxW || c.Height > ts.maxH) {
			filterFailed = true
		}
	}
	threshold := probe.SpeedThreshold(cfg, c.Width, c.Height)
	if c.Speed+1e-9 < threshold {
		filterFailed = true
	}
	return filterFailed
}
