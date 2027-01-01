package engine

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/live"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
)

func writeOutputs(cfg *config.Config, tmpl *model.Template, logf func(string, ...any)) (*model.ResultStats, int, error) {
	loc, err := time.LoadLocation(cfg.Get("time_zone"))
	if err != nil || loc == nil {
		loc = time.Local
	}
	now := time.Now().In(loc)
	base := cfg.PublicBase()
	epgURL := "/epg/epg.gz"
	if base != "" {
		epgURL = base + epgURL
	}
	var txt strings.Builder
	updateLine := now.Format("2006-01-02 15:04:05")
	if cfg.Bool("open_update_time") {
		txt.WriteString("🕘️更新时间,#genre#\n")
		if base != "" {
			fmt.Fprintf(&txt, "%s,%s/m3u\n", updateLine, base)
		} else {
			fmt.Fprintf(&txt, "%s,\n", updateLine)
		}
	}
	var m3u strings.Builder
	fmt.Fprintf(&m3u, "#EXTM3U x-tvg-url=\"%s\"\n", epgURL)
	logoBase := strings.TrimRight(cfg.Get("logo_url"), "/")
	logoExt := strings.TrimPrefix(cfg.Get("logo_type"), ".")
	if logoExt == "" {
		logoExt = "png"
	}
	urlInfo := cfg.Bool("open_url_info")
	used := 0
	urlsTotal := 0
	groups := map[string]bool{}
	lastGroup := ""
	manifest := live.NewManifest(cfg.PublicBase())
	entries := buildOutputEntries(cfg, tmpl, manifest)
	for _, entry := range entries {
		if len(entry.Results) == 0 {
			continue
		}
		used++
		groups[entry.Group] = true
		if entry.Group != lastGroup {
			fmt.Fprintf(&txt, "%s,#genre#\n", entry.Group)
			lastGroup = entry.Group
		}
		logo := ""
		if logoBase != "" {
			logo = logoBase + "/" + url.PathEscape(entry.TvgName) + "." + logoExt
		}
		for _, c := range entry.Results {
			urlsTotal++
			fmt.Fprintf(&txt, "%s,%s\n", entry.Name, c.URL)
			display := entry.Name
			if urlInfo {
				extra := ""
				if c.Speed > 0 {
					extra += fmt.Sprintf(" %.2fMiB/s", c.Speed)
				}
				if c.Resolution != "" {
					extra += " " + c.Resolution
				}
				if c.BitrateKbps > 0 {
					extra += fmt.Sprintf(" %dkbps", c.BitrateKbps)
				}
				if extra != "" {
					display = entry.Name + " [" + strings.TrimSpace(extra) + "]"
				}
			}
			fmt.Fprintf(&m3u, "#EXTINF:-1 tvg-id=\"%s\" tvg-name=\"%s\" tvg-logo=\"%s\" group-title=\"%s\",%s\n%s\n",
				attr(entry.TvgName), attr(entry.TvgName), attr(logo), attr(entry.Group), display, c.URL)
		}
	}
	txtPath := cfg.FinalTXTPath()
	m3uPath := cfg.FinalM3UPath()
	if err := os.MkdirAll(filepath.Dir(txtPath), 0o755); err != nil {
		return nil, 0, err
	}
	if err := writeAtomic(txtPath, []byte(txt.String())); err != nil {
		return nil, 0, err
	}
	if err := writeAtomic(m3uPath, []byte(m3u.String())); err != nil {
		return nil, 0, err
	}
	if err := manifest.Save(cfg.LiveManifestPath()); err != nil {
		return nil, 0, err
	}
	// Keep a snapshot next to the config, mirroring the legacy behavior.
	snapDir := filepath.Join(cfg.ConfigDir, ".snapshot")
	if os.MkdirAll(snapDir, 0o755) == nil {
		_ = writeAtomic(filepath.Join(snapDir, "result.txt"), []byte(txt.String()))
		_ = writeAtomic(filepath.Join(snapDir, "result.m3u"), []byte(m3u.String()))
	}
	st, _ := os.Stat(txtPath)
	size := int64(0)
	mtime := float64(now.Unix())
	if st != nil {
		size = st.Size()
		mtime = float64(st.ModTime().UnixNano()) / 1e9
	}
	firstLines := make([]string, 0, 8)
	for i, line := range strings.Split(txt.String(), "\n") {
		if i >= 8 {
			break
		}
		if line != "" {
			firstLines = append(firstLines, line)
		}
	}
	stats := &model.ResultStats{
		Exists: used > 0, Channels: used, URLs: urlsTotal, Groups: len(groups),
		Size: size, MTime: mtime, FirstLines: firstLines, UpdateLine: updateLine,
	}
	return stats, used, nil
}

func attr(s string) string {
	r := strings.NewReplacer(`"`, `'`, "\n", " ", "\r", " ")
	return r.Replace(s)
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// outEntry is one emitted channel block; tier suffix/group modes split a
// template channel into multiple entries, one per quality tier.
type outEntry struct {
	Name    string // display name in TXT/M3U
	TvgName string // original channel name for EPG/logo matching
	Group   string
	Results []*model.Candidate
}

func buildOutputEntries(cfg *config.Config, tmpl *model.Template, manifest *live.Manifest) []outEntry {
	mode := tierMode(cfg)
	var out []outEntry
	switch mode {
	case "lines":
		usedSlugs := map[string]int{}
		for idx, ch := range tmpl.Channels {
			if len(ch.Results) == 0 {
				continue
			}
			buckets := buildLineBuckets(ch.Results)
			if len(buckets) == 0 {
				continue
			}
			slug := live.UniqueSlug(ch.Name, idx, usedSlugs)
			lc := &live.Channel{Name: ch.Name, Group: ch.Group, Tiers: map[string][]live.Candidate{}}
			results := make([]*model.Candidate, 0, len(buckets))
			for _, b := range buckets {
				pool := make([]live.Candidate, 0, 6)
				for i, c := range b.Candidates {
					if i >= 6 {
						break
					}
					pool = append(pool, toLiveCandidate(c))
				}
				lc.Tiers[b.Tier] = pool
				primary := *b.Candidates[0]
				primary.URL = live.LineURL(cfg.PublicBase(), slug, b.Tier)
				primary.Tier = b.Tier
				primary.TierLabel = tierLabel(b.Tier)
				results = append(results, &primary)
			}
			manifest.Channels[slug] = lc
			out = append(out, outEntry{
				Name:    ch.Name,
				TvgName: ch.Name,
				Group:   ch.Group,
				Results: results,
			})
		}
	case "suffix":
		for _, ch := range tmpl.Channels {
			if len(ch.Results) == 0 {
				continue
			}
			for _, tier := range tierOrder {
				items := resultsOfTier(ch.Results, tier)
				if len(items) == 0 {
					continue
				}
				label := tierLabel(tier)
				out = append(out, outEntry{
					Name:    tierSuffix(ch.Name, label),
					TvgName: ch.Name,
					Group:   ch.Group,
					Results: items,
				})
			}
		}
	case "group":
		groupSeen := map[string]bool{}
		for _, ch := range tmpl.Channels {
			_ = ch
			groupSeen[ch.Group] = true
		}
		// Emit one contiguous block per (tier, original group) so TXT genre
		// headers never repeat and TV clients keep clean groups.
		for _, tier := range tierOrder {
			label := tierLabel(tier)
			for _, group := range tmpl.Groups {
				if !groupSeen[group] {
					continue
				}
				first := true
				for _, ch := range tmpl.Channels {
					if ch.Group != group || len(ch.Results) == 0 {
						continue
					}
					items := resultsOfTier(ch.Results, tier)
					if len(items) == 0 {
						continue
					}
					if first {
						// Marker entry not emitted; the first real entry below
						// carries the combined group name.
						first = false
					}
					out = append(out, outEntry{
						Name:    ch.Name,
						TvgName: ch.Name,
						Group:   group + "·" + label,
						Results: items,
					})
				}
			}
		}
	default:
		for _, ch := range tmpl.Channels {
			if len(ch.Results) == 0 {
				continue
			}
			out = append(out, outEntry{
				Name:    ch.Name,
				TvgName: ch.Name,
				Group:   ch.Group,
				Results: ch.Results,
			})
		}
	}
	return out
}

func resultsOfTier(items []*model.Candidate, tier string) []*model.Candidate {
	out := make([]*model.Candidate, 0, len(items))
	for _, c := range items {
		t := c.Tier
		if t == "" {
			t = TierSD
		}
		if t == tier {
			out = append(out, c)
		}
	}
	return out
}

func toLiveCandidate(c *model.Candidate) live.Candidate {
	headers := make(map[string]string, len(c.Headers))
	for k, v := range c.Headers {
		headers[k] = v
	}
	if len(headers) == 0 {
		headers = nil
	}
	return live.Candidate{
		URL:         c.URL,
		Headers:     headers,
		Speed:       c.Speed,
		Resolution:  c.Resolution,
		BitrateKbps: c.BitrateKbps,
	}
}
