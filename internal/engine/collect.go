package engine

import (
	"context"
	"os"
	"strings"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/live"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
	"github.com/Caigoh/IPTV-API-GO/internal/sources"
)

func (e *Engine) collect(ctx context.Context, cfg *config.Config, tmpl *model.Template, resolver *sources.Resolver) {
	blacklist := sources.LoadKeywords(cfg.ConfigFile("blacklist.txt"))
	isBlack := func(u string) bool {
		low := strings.ToLower(u)
		for _, k := range blacklist {
			if k != "" && strings.Contains(low, strings.ToLower(k)) {
				return true
			}
		}
		return false
	}
	add := func(ch *model.Channel, ent sources.Entry, src string, headers map[string]string) {
		u := strings.TrimSpace(ent.URL)
		if u == "" || isBlack(u) {
			return
		}
		if !(strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "rtmp://") || strings.HasPrefix(u, "rtsp://")) {
			return
		}
		// Never re-ingest our own /live/ proxy lines as upstream candidates
		// (history reads the previous playlist, which in lines mode contains
		// proxy URLs).
		if base := strings.TrimRight(cfg.PublicBase(), "/"); base != "" && strings.HasPrefix(u, base+"/live/") {
			return
		}
		h := ent.Headers
		if h == nil {
			h = headers
		}
		ch.Candidates = append(ch.Candidates, &model.Candidate{
			URL: u, Name: ent.Name, Source: src, Headers: h,
			Whitelist: src == "whitelist", OK: src == "whitelist",
		})
	}

	// 1. Whitelist: per-channel entries first, then global URL-only lines.
	// CCTV gateway URLs (unified /ysp/<slug>.m3u8 or legacy :8768) are
	// extracted as built-in CCTV candidates and availability-checked instead
	// of being blindly kept as untested whitelist entries.
	var globalWL []sources.Entry
	for _, ent := range sources.LoadWhitelist(cfg.ConfigFile("whitelist.txt")) {
		if slug := cctvSlugFromURL(ent.URL); slug != "" {
			if ch := resolver.Resolve(ent.Name); ch != nil {
				ch.Candidates = append(ch.Candidates, &model.Candidate{
					URL:      cctvCandidateURL(cfg, ent.URL, slug),
					Name:     ent.Name,
					Source:   "cctv",
					CCTVSlug: slug,
					OK:       true,
				})
			}
			continue
		}
		if ent.Name == "" {
			globalWL = append(globalWL, ent)
			continue
		}
		if ch := resolver.Resolve(ent.Name); ch != nil {
			add(ch, ent, "whitelist", nil)
		}
	}
	if len(globalWL) > 0 {
		for _, ch := range tmpl.Channels {
			for _, ent := range globalWL {
				add(ch, ent, "whitelist", nil)
			}
		}
	}

	// 2. Local list.
	localNum := cfg.Int("local_num")
	if cfg.Bool("open_local") {
		localCount := map[*model.Channel]int{}
		for _, ent := range sources.LoadLocal(cfg.ConfigFile("local.txt")) {
			ch := resolver.Resolve(ent.Name)
			if ch == nil {
				continue
			}
			if localNum > 0 && localCount[ch] >= localNum {
				continue
			}
			localCount[ch]++
			add(ch, ent, "local", nil)
		}
	}

	// 3. Remote subscriptions.
	subNum := cfg.Int("subscribe_num")
	if cfg.Bool("open_subscribe") {
		entries := sources.FetchSubscriptions(ctx, cfg, e.logf)
		subCount := map[*model.Channel]int{}
		for _, ent := range entries {
			ch := resolver.Resolve(ent.Name)
			if ch == nil {
				continue
			}
			if subNum > 0 && subCount[ch] >= subNum {
				continue
			}
			subCount[ch]++
			add(ch, ent, "subscribe", nil)
		}
		e.logf("订阅源共解析 %d 条", len(entries))
	}

	// 4. Previous result as history fallback (lowest priority).
	if cfg.Bool("open_history") {
		for _, p := range []string{cfg.FinalM3UPath(), cfg.FinalTXTPath()} {
			data, err := os.ReadFile(p)
			if err != nil || len(data) == 0 {
				continue
			}
			for _, ent := range sources.ParseList(data) {
				if strings.Contains(ent.Name, "更新时间") {
					continue
				}
				if ch := resolver.Resolve(ent.Name); ch != nil {
					add(ch, ent, "history", nil)
				}
			}
			break
		}
	}

	// In lines mode the previous playlist only carries proxy URLs; restore the
	// real upstream pools from the persisted manifest so a transient
	// subscription failure does not drop channels or same-tier backups.
	if tierMode(cfg) == "lines" {
		if man, err := live.LoadManifest(cfg.LiveManifestPath()); err == nil {
			for _, lc := range man.Channels {
				if lc == nil {
					continue
				}
				ch := resolver.Resolve(lc.Name)
				if ch == nil {
					continue
				}
				for _, tier := range tierOrder {
					for _, c := range lc.Tiers[tier] {
						add(ch, sources.Entry{Name: lc.Name, URL: c.URL, Headers: c.Headers}, "history", nil)
					}
				}
			}
		}
	}

	// Dedupe, enforce per-channel probe cap and drop empty channels later.
	speedLimit := cfg.Int("speed_test_limit")
	for _, ch := range tmpl.Channels {
		seen := map[string]bool{}
		out := make([]*model.Candidate, 0, len(ch.Candidates))
		nonWL := 0
		for _, c := range ch.Candidates {
			if seen[c.URL] {
				continue
			}
			if !c.Whitelist && speedLimit > 0 && nonWL >= speedLimit {
				continue
			}
			seen[c.URL] = true
			if !c.Whitelist {
				nonWL++
			}
			out = append(out, c)
		}
		ch.Candidates = out
	}
}
