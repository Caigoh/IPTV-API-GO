package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/iptype"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
	"github.com/Caigoh/IPTV-API-GO/internal/probe"
	"github.com/Caigoh/IPTV-API-GO/internal/sources"
)

func (e *Engine) testAll(ctx context.Context, cfg *config.Config, tmpl *model.Template) {
	timeout := time.Duration(cfg.Int("speed_test_timeout")) * time.Second
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	client := sources.NewHTTPClient(cfg, 0)
	ts := &testSettings{
		opt: probe.Options{
			UserAgent: cfg.Get("user_agent"),
			FilterAd:  cfg.Bool("open_filter_ad"),
			Timeout:   timeout,
			Client:    client,
		},
		sortBy:            cfg.Get("sort_by"),
		ipvFilter:         strings.ToLower(strings.TrimSpace(cfg.Get("ipv_type"))),
		ipvPref:           iptype.ExpandPreference(cfg.ParseList("ipv_type_prefer")),
		originPref:        cfg.ParseList("origin_type_prefer"),
		openSupply:        cfg.Bool("open_supply"),
		filterHost:        cfg.Bool("speed_test_filter_host"),
		whitelistFirst:    cfg.Bool("whitelist_first"),
		whitelistFirstSet: true,
		hostCache:         map[string]probe.Result{},
		cctvSem:           make(chan struct{}, 2),
		probeSem:          make(chan struct{}, 48),
	}
	if ts.ipvFilter == "" {
		ts.ipvFilter = "all"
	}
	ts.quickTarget = cfg.Int("output_urls_limit")
	if v := cfg.Int("speed_test_target"); v > 0 {
		ts.quickTarget = v
	}
	if v := cfg.Int("quick_test_target"); v > 0 {
		ts.quickTarget = v
	}
	if ts.quickTarget < 1 {
		ts.quickTarget = 10
	}
	ts.wantTiers = tierMode(cfg) == "lines"
	if ts.wantTiers {
		// Keep probing a little longer until all three tiers are found or the
		// candidate budget is consumed; otherwise quick test often stops after
		// ten 1080p lines and never discovers HD/SD alternatives.
		ts.linesCap = ts.quickTarget * 2
		if ts.linesCap < 12 {
			ts.linesCap = 12
		}
		if ts.linesCap > 24 {
			ts.linesCap = 24
		}
	}
	ts.full = cfg.Bool("open_full_speed_test") || strings.EqualFold(cfg.Get("speed_test_mode"), "full")
	ts.speedTest = cfg.Bool("open_speed_test")
	ts.minW, ts.minH, _ = config.ParseResolution(cfg.Get("min_resolution"))
	ts.maxW, ts.maxH, _ = config.ParseResolution(cfg.Get("max_resolution"))

	workers := workersFor(cfg)
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, ch := range tmpl.Channels {
		if len(ch.Candidates) == 0 {
			continue
		}
		wg.Add(1)
		go func(ch *model.Channel) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			e.testChannel(ctx, cfg, ch, ts)
		}(ch)
	}
	wg.Wait()
}

func (e *Engine) testChannel(ctx context.Context, cfg *config.Config, ch *model.Channel, ts *testSettings) {
	primary := make([]*model.Candidate, 0, ts.quickTarget)
	supply := make([]*model.Candidate, 0, 4)
	tested, passed, failed := 0, 0, 0
	var tierMask atomic.Int32
	markTier := func(c *model.Candidate) {
		assignTier(cfg, c)
		addTierBit(&tierMask, tierBit(c.Tier))
	}

	// Special entries (built-in CCTV gateway and whitelist) are handled first
	// and always placed ahead of normal sources.
	eligible := make([]*model.Candidate, 0, len(ch.Candidates))
	for _, c := range ch.Candidates {
		if c.Source == "cctv" {
			ok, msg := e.runCCTVCheck(c.CCTVSlug)
			if !ok {
				failed++
				c.Error = "央视频网关检测失败: " + msg
				e.speedf("%s：央视频线路 %s 检测失败，跳过置顶（%s）", ch.Name, c.CCTVSlug, msg)
				continue
			}
			c.OK = true
			c.IPvType = "ipv4"
			c.Resolution = "1920x1080"
			if !ts.whitelistFirstEnabled() && ts.speedTest {
				// whitelist_first=false means "按检测结果": measure the
				// gateway line's real speed instead of blindly placing it
				// ahead of faster direct sources.
				ts.cctvSem <- struct{}{}
				probeURL := c.URL
				if strings.Contains(probeURL, "?") {
					probeURL += "&tier=1080"
				} else {
					probeURL += "?tier=1080"
				}
				res := probe.Test(ctx, probeURL, c.Headers, ts.opt)
				<-ts.cctvSem
				if res.OK {
					c.Width, c.Height, c.Resolution = res.Width, res.Height, res.Resolution
					c.BitrateKbps, c.Codec, c.LatencyMs, c.Speed = res.BitrateKbps, res.Codec, res.LatencyMs, res.Speed
				}
			}
			markTier(c)
			primary = append(primary, c)
			passed++
			continue
		}
		if c.Whitelist {
			// Whitelisted lines skip speed filtering, but lines mode still
			// needs their real resolution so they do not all fall back to the
			// "标清" guess and crowd out real tiers.
			if ts.wantTiers && ts.speedTest {
				ts.cctvSem <- struct{}{}
				probeURL := c.URL
				if strings.Contains(probeURL, "?") {
					probeURL += "&tier=1080"
				} else {
					probeURL += "?tier=1080"
				}
				res := probe.Test(ctx, probeURL, c.Headers, ts.opt)
				<-ts.cctvSem
				if res.OK {
					c.Width, c.Height, c.Resolution = res.Width, res.Height, res.Resolution
					c.BitrateKbps, c.Codec, c.LatencyMs = res.BitrateKbps, res.Codec, res.LatencyMs
				}
			}
			markTier(c)
			primary = append(primary, c)
			passed++
			continue
		}
		if c.IPvType == "" {
			c.IPvType = iptype.OfURL(c.URL)
		}
		if ts.ipvFilter != "all" && c.IPvType != ts.ipvFilter {
			failed++
			c.Error = "协议类型不匹配（配置：" + ts.ipvFilter + "）"
			continue
		}
		if !ts.speedTest {
			c.OK = true
			primary = append(primary, c)
			passed++
			continue
		}
		eligible = append(eligible, c)
	}

	// Speed-test candidates of a channel concurrently so dead sources do not
	// serialize the whole channel into minutes. A global probe semaphore caps
	// total socket concurrency across all channel workers.
	if len(eligible) > 0 && (ts.full || len(primary) < ts.quickTarget || (ts.wantTiers && tierMask.Load()&tierMaskAll != tierMaskAll)) {
		tested = len(eligible)
		cctx, cancel := context.WithCancel(ctx)
		defer cancel()
		type outcome struct {
			idx  int
			c    *model.Candidate
			res  probe.Result
			skip bool
		}
		var primaryN atomic.Int32
		primaryN.Store(int32(len(primary)))
		jobs := make(chan int)
		results := make(chan outcome, len(eligible))
		perChannel := 4
		if ts.full {
			perChannel = 6
		}
		if perChannel > len(eligible) {
			perChannel = len(eligible)
		}
		var wg sync.WaitGroup
		for w := 0; w < perChannel; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					if cctx.Err() != nil {
						return
					}
					c := eligible[idx]
					select {
					case ts.probeSem <- struct{}{}:
					case <-cctx.Done():
						return
					}
					res := ts.probeHost(cctx, c)
					<-ts.probeSem
					if cctx.Err() != nil {
						results <- outcome{idx: idx, c: c, skip: true}
						return
					}
					if res.OK {
						c.OK = true
						c.Speed = res.Speed
						c.Width, c.Height, c.Resolution = res.Width, res.Height, res.Resolution
						c.BitrateKbps, c.Codec = res.BitrateKbps, res.Codec
						c.LatencyMs = res.LatencyMs
						assignTier(cfg, c)
						if !ts.filterFailed(cfg, c) {
							addTierBit(&tierMask, tierBit(c.Tier))
							n := primaryN.Add(1)
							if !ts.full {
								if ts.wantTiers {
									allTiers := tierMask.Load()&tierMaskAll == tierMaskAll
									if (n >= int32(ts.quickTarget) && allTiers) || n >= int32(ts.linesCap) {
										cancel()
									}
								} else if n >= int32(ts.quickTarget) {
									cancel()
								}
							}
						}
					}
					results <- outcome{idx: idx, c: c, res: res}
				}
			}()
		}
		go func() {
			next := 0
			for {
				if !ts.full && primaryN.Load() >= int32(ts.quickTarget) {
					stop := true
					if ts.wantTiers {
						allTiers := tierMask.Load()&tierMaskAll == tierMaskAll
						stop = allTiers || primaryN.Load() >= int32(ts.linesCap)
					}
					if stop {
						close(jobs)
						return
					}
				}
				if next >= len(eligible) {
					close(jobs)
					return
				}
				select {
				case jobs <- next:
					next++
				case <-cctx.Done():
					close(jobs)
					return
				}
			}
		}()
		go func() { wg.Wait(); close(results) }()

		outcomes := make([]outcome, len(eligible))
		seen := make([]bool, len(eligible))
		for o := range results {
			outcomes[o.idx] = o
			seen[o.idx] = true
		}
		for idx, o := range outcomes {
			if !seen[idx] || o.skip {
				continue
			}
			c := o.c
			res := o.res
			if !res.OK {
				failed++
				c.Error = res.Err
				continue
			}
			c.OK = true
			c.Speed = res.Speed
			c.Width, c.Height, c.Resolution = res.Width, res.Height, res.Resolution
			c.BitrateKbps, c.Codec = res.BitrateKbps, res.Codec
			c.LatencyMs = res.LatencyMs
			assignTier(cfg, c)
			if ts.filterFailed(cfg, c) {
				if ts.openSupply {
					c.Supply = true
					supply = append(supply, c)
					passed++
				} else {
					failed++
				}
			} else {
				primary = append(primary, c)
				passed++
			}
		}
	}
	sortCandidates(primary, ts.sortBy, ts.whitelistFirstEnabled())
	sortCandidates(supply, ts.sortBy, ts.whitelistFirstEnabled())
	all := append(primary, supply...)
	all = finalizeResults(all, ts)
	for _, c := range all {
		assignTier(cfg, c)
	}
	target := cfg.Int("output_urls_limit")
	if target < 1 {
		target = 10
	}
	if tierMode(cfg) == "lines" {
		// Keep every viable candidate; output builds same-tier backup pools
		// and only exposes up to three proxy lines per channel.
		ch.Results = all
	} else {
		if len(all) > target {
			all = all[:target]
		}
		ch.Results = all
	}
	summary := "无"
	if len(all) > 0 {
		parts := make([]string, 0, len(all))
		for _, c := range all {
			tag := c.Source
			if c.Source == "cctv" {
				tag = "央视频"
			}
			if c.Speed > 0 {
				tag = fmt.Sprintf("%.2fMiB/s", c.Speed) + " " + tag
			}
			if c.Resolution != "" {
				tag += " " + c.Resolution
			}
			if c.TierLabel != "" {
				tag += "[" + c.TierLabel + "]"
			}
			if c.IPvType != "" {
				tag += " " + c.IPvType
			}
			parts = append(parts, tag)
		}
		summary = strings.Join(parts, ", ")
	}
	if tested > 0 || len(all) > 0 {
		e.speedf("%s：候选 %d，测速 %d，通过 %d，淘汰 %d → %d 条（%s）", ch.Name, len(ch.Candidates), tested, passed, failed, len(all), summary)
	}
}

// finalizeResults applies legacy ipv_type_prefer and origin_type_prefer bucket
// ordering. Whitelist and built-in CCTV entries are always kept first.
