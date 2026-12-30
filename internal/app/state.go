package app

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/Caigoh/IPTV-API-GO/internal/model"
)

// State builds the JSON payload for GET /api/state.
func (a *App) State(base string) map[string]any {
	cfg := a.Config()
	if base == "" {
		base = cfg.PublicBase()
	}
	base = strings.TrimRight(base, "/")
	a.mu.Lock()
	run := a.run
	res := a.result
	events := append([]model.RuntimeEvent(nil), a.events...)
	cpu := math.Round(a.cpuPct*10) / 10
	mem, limit, hasRes := a.memBytes, a.memLimit, a.hasRes
	started := a.startedAt
	a.mu.Unlock()

	procs := map[string]any{
		"main":    model.RuntimeProcess{PID: os.Getpid(), Alive: true, StartedAt: started},
		"service": model.RuntimeProcess{PID: os.Getpid(), Alive: true, StartedAt: started},
	}
	if snap := a.CCTV.Snapshot(); snap != nil {
		procs["ysp"] = snap
	}
	cctvBase := base + "/ysp"
	links := map[string]string{
		"m3u":           base + "/m3u",
		"txt":           base + "/txt",
		"epg":           base + "/epg/epg.gz",
		"content":       base + "/content",
		"log":           base + "/log/result",
		"cctv_base":     cctvBase,
		"cctv_m3u":      cctvBase + "/all.m3u",
		"cctv_playlist": cctvBase + "/<slug>.m3u8",
		"cctv_health":   cctvBase + "/health",
		"cctv_diag":     cctvBase + "/diag",
	}
	resources := map[string]any{"cpu_percent": nil, "mem_bytes": nil, "mem_limit": nil}
	if hasRes {
		resources = map[string]any{"cpu_percent": cpu, "mem_bytes": mem, "mem_limit": limit}
	}
	return map[string]any{
		"ok":            true,
		"version":       Version,
		"run_state":     run,
		"result":        res,
		"resources":     resources,
		"links":         links,
		"next_schedule": a.NextScheduleText(),
		"runtime": map[string]any{
			"processes": procs,
			"events":    events,
		},
	}
}

// LogFile maps panel log tab names to files.
func (a *App) LogFile(name string) string {
	dir := a.Config().LogDir()
	switch name {
	case "result":
		return filepath.Join(dir, "result.log")
	case "speed":
		return filepath.Join(dir, "speed.log")
	case "unmatch":
		return filepath.Join(dir, "unmatch.log")
	default:
		return filepath.Join(dir, "log.txt")
	}
}

// TailLines returns up to n last lines of path.
func TailLines(path string, n int) (string, bool) {
	if n <= 0 {
		n = 300
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", false
	}
	const maxRead = 512 << 10
	start := int64(0)
	if st.Size() > maxRead {
		start = st.Size() - maxRead
	}
	_, _ = f.Seek(start, 0)
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if start > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n"), true
}
