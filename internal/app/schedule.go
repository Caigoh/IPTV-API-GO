package app

import (
	"strconv"
	"strings"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/cron"
)

func locationOf(cfg *config.Config) *time.Location {
	loc, err := time.LoadLocation(cfg.Get("time_zone"))
	if err != nil || loc == nil {
		return time.Local
	}
	return loc
}

// computeNext returns the next scheduled run strictly after now.
func computeNext(cfg *config.Config, now time.Time) time.Time {
	loc := locationOf(cfg)
	local := now.In(loc)
	switch cfg.Get("update_mode") {
	case "cron":
		spec, err := cron.Parse(cfg.Get("update_cron"))
		if err == nil {
			return spec.Next(local)
		}
		fallthrough
	case "time":
		times := parseTimes(cfg.Get("update_times"))
		if len(times) == 0 {
			times = [][2]int{{6, 0}, {18, 0}}
		}
		best := time.Time{}
		for day := 0; day <= 1; day++ {
			for _, hm := range times {
				cand := time.Date(local.Year(), local.Month(), local.Day()+day, hm[0], hm[1], 0, 0, loc)
				if cand.After(now) && (best.IsZero() || cand.Before(best)) {
					best = cand
				}
			}
		}
		if !best.IsZero() {
			return best
		}
	default: // interval
		hours := cfg.Int("update_interval")
		if hours <= 0 {
			hours = 12
		}
		return now.Add(time.Duration(hours) * time.Hour)
	}
	return now.Add(12 * time.Hour)
}

func parseTimes(s string) [][2]int {
	var out [][2]int
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.Split(part, ":")
		if len(kv) != 2 {
			continue
		}
		h, e1 := strconv.Atoi(strings.TrimSpace(kv[0]))
		m, e2 := strconv.Atoi(strings.TrimSpace(kv[1]))
		if e1 == nil && e2 == nil && h >= 0 && h <= 23 && m >= 0 && m <= 59 {
			out = append(out, [2]int{h, m})
		}
	}
	return out
}

// NextScheduleText is used by logs and diagnostics.
func (a *App) NextScheduleText() string {
	a.mu.Lock()
	next := a.schedNext
	a.mu.Unlock()
	if next.IsZero() {
		return "尚未计算"
	}
	return next.Format("2006-01-02 15:04:05")
}
