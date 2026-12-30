package app

import (
	"bufio"
	"os"
	"regexp"
	"strings"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
)

var updateLineRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2},`)

func isStreamURL(u string) bool {
	u = strings.TrimSpace(u)
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "rtmp://") || strings.HasPrefix(u, "rtsp://")
}

// scanResult reconstructs statistics for an existing result file on startup.
func scanResult(cfg *config.Config) model.ResultStats {
	path := cfg.ResultTXTPath()
	st, err := os.Stat(path)
	if err != nil {
		return scanM3U(cfg)
	}
	f, err := os.Open(path)
	if err != nil {
		return model.ResultStats{}
	}
	defer f.Close()
	groups := map[string]bool{}
	channels := map[string]string{}
	urls := 0
	updateLine := ""
	first := []string{}
	group := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if len(first) < 8 {
			first = append(first, line)
		}
		if strings.Contains(line, ",#genre#") {
			group = strings.TrimSpace(strings.SplitN(line, ",", 2)[0])
			continue
		}
		idx := strings.LastIndex(line, ",")
		if idx < 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		u := strings.TrimSpace(line[idx+1:])
		if updateLineRe.MatchString(line) && isStreamURL(u) {
			updateLine = name
			continue
		}
		if !isStreamURL(u) {
			continue
		}
		urls++
		channels[name] = group
		if group != "" {
			groups[group] = true
		}
	}
	if urls == 0 {
		return scanM3U(cfg)
	}
	return model.ResultStats{
		Exists: true, Channels: len(channels), URLs: urls, Groups: len(groups),
		Size: st.Size(), MTime: float64(st.ModTime().UnixNano()) / 1e9,
		FirstLines: first, UpdateLine: updateLine,
	}
}

func scanM3U(cfg *config.Config) model.ResultStats {
	path := cfg.ResultM3UPath()
	st, err := os.Stat(path)
	if err != nil {
		return model.ResultStats{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return model.ResultStats{}
	}
	groups := map[string]bool{}
	channels := map[string]bool{}
	urls := 0
	first := []string{}
	pending := ""
	groupRe := regexp.MustCompile(`group-title="([^"]*)"`)
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if len(first) < 8 {
			first = append(first, line)
		}
		if strings.HasPrefix(line, "#EXTINF") {
			name := ""
			if idx := strings.LastIndex(line, ","); idx >= 0 {
				name = strings.TrimSpace(line[idx+1:])
			}
			pending = name
			if m := groupRe.FindStringSubmatch(line); m != nil && name != "" {
				groups[m[1]] = true
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if pending != "" && isStreamURL(line) {
			channels[pending] = true
			urls++
		}
		pending = ""
	}
	if urls == 0 {
		return model.ResultStats{}
	}
	return model.ResultStats{
		Exists: true, Channels: len(channels), URLs: urls, Groups: len(groups),
		Size: st.Size(), MTime: float64(st.ModTime().UnixNano()) / 1e9, FirstLines: first,
	}
}
