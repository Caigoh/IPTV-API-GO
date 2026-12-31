package engine

import (
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
)

// Tier keys in display order: 超清 / 高清 / 标清.
const (
	TierUHD = "uhd"
	TierHD  = "hd"
	TierSD  = "sd"

	tierMaskAll = 1 | 2 | 4
)

func tierBit(tier string) int32 {
	switch tier {
	case TierUHD:
		return 1
	case TierHD:
		return 2
	default:
		return 4
	}
}

func addTierBit(mask *atomic.Int32, bit int32) {
	for {
		old := mask.Load()
		if old&bit != 0 {
			return
		}
		if mask.CompareAndSwap(old, old|bit) {
			return
		}
	}
}

var tierOrder = []string{TierUHD, TierHD, TierSD}

var tierLabels = map[string]string{
	TierUHD: "超清",
	TierHD:  "高清",
	TierSD:  "标清",
}

func tierLabel(key string) string {
	if v, ok := tierLabels[key]; ok {
		return v
	}
	return "标清"
}

// assignTier classifies a candidate by resolution thresholds configured in
// tier_uhd_resolution / tier_hd_resolution. Missing resolution falls back to
// hints in the URL/name so whitelist-only entries are still grouped.
func assignTier(cfg *config.Config, c *model.Candidate) {
	w, h := c.Width, c.Height
	if w <= 0 || h <= 0 {
		if c.Resolution != "" {
			w, h, _ = config.ParseResolution(c.Resolution)
		}
	}
	uhdW, uhdH, _ := config.ParseResolution(cfg.Get("tier_uhd_resolution"))
	hdW, hdH, _ := config.ParseResolution(cfg.Get("tier_hd_resolution"))
	if uhdW <= 0 || uhdH <= 0 {
		uhdW, uhdH = 1920, 1080
	}
	if hdW <= 0 || hdH <= 0 {
		hdW, hdH = 1280, 720
	}
	if w <= 0 || h <= 0 {
		hint := strings.ToLower(c.URL + " " + c.Name)
		switch {
		case containsAny(hint, "2160p", "2160", "4k", "uhd", "超清"):
			c.Tier = TierUHD
		case containsAny(hint, "1080p", "1080", "fhd"):
			c.Tier = TierUHD
		case containsAny(hint, "720p", "720", "hd", "高清"):
			c.Tier = TierHD
		default:
			c.Tier = TierSD
		}
	} else if w >= uhdW && h >= uhdH {
		c.Tier = TierUHD
	} else if w >= hdW && h >= hdH {
		c.Tier = TierHD
	} else {
		c.Tier = TierSD
	}
	c.TierLabel = tierLabel(c.Tier)
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// tierMode returns the normalized output scheme: off | lines | suffix | group.
func tierMode(cfg *config.Config) string {
	switch strings.ToLower(strings.TrimSpace(cfg.Get("output_tier_mode"))) {
	case "lines", "suffix", "group":
		return strings.ToLower(strings.TrimSpace(cfg.Get("output_tier_mode")))
	default:
		return "off"
	}
}

// tierSuffix keeps channel naming friendly for simple TV clients.
func tierSuffix(name, label string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return label
	}
	r := []rune(name)
	last := r[len(r)-1]
	if unicode.IsPunct(last) || unicode.IsSymbol(last) {
		return name + " " + label
	}
	return name + " [" + label + "]"
}

// pickTierLines picks the best candidate of each quality tier (UHD, HD, SD)
// so a channel can expose the three qualities as ordered lines while keeping
// its original name and EPG id. When a channel has fewer than `limit` detected
// tiers (many IPTV streams do not advertise resolution in their HLS metadata),
// the remaining slots are filled with the next best lines so the channel still
// carries up to three switchable lines.
func pickTierLines(items []*model.Candidate, limit int) []*model.Candidate {
	if limit < 1 {
		limit = 3
	}
	out := make([]*model.Candidate, 0, limit)
	used := make(map[*model.Candidate]bool, limit)
	for _, tier := range tierOrder {
		for _, c := range items {
			t := c.Tier
			if t == "" {
				t = TierSD
			}
			if t == tier {
				out = append(out, c)
				used[c] = true
				break
			}
		}
		if len(out) >= limit {
			break
		}
	}
	if len(out) < limit {
		for _, c := range items {
			if used[c] {
				continue
			}
			out = append(out, c)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}
