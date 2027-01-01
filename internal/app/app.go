// Package app wires the configuration, update engine, scheduler, resource
// sampler, native CCTV gateway and runtime state together.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/cctv"
	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/engine"
	"github.com/Caigoh/IPTV-API-GO/internal/live"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
)

const Version = "1.2.9"

type App struct {
	WorkDir string

	mu            sync.Mutex
	cfg           *config.Config
	run           model.RunState
	result        model.ResultStats
	updating      bool
	pendingUpdate string
	events        []model.RuntimeEvent
	startedAt     float64
	schedNext     time.Time
	cpuPct        float64
	memBytes      int64
	memLimit      int64
	hasRes        bool
	lastCPU       uint64
	lastCPUT      time.Time

	CCTV *cctv.Service
	Live *live.Manager
}

func New(workDir string) (*App, error) {
	if workDir == "" {
		workDir = config.EnvOr("APP_WORKDIR", "/iptv-go")
	}
	cfg, err := config.Load(workDir)
	if err != nil {
		return nil, err
	}
	_ = os.MkdirAll(cfg.OutputDir, 0o755)
	_ = os.MkdirAll(cfg.LogDir(), 0o755)
	a := &App{WorkDir: cfg.WorkDir, cfg: cfg, startedAt: float64(time.Now().UnixNano()) / 1e9}
	cctvPublic := strings.TrimRight(strings.TrimSpace(os.Getenv("CCTV_PUBLIC_URL")), "/")
	if cctvPublic == "" {
		cctvPublic = cfg.CCTVBase()
	}
	cctvEPG := strings.TrimSpace(os.Getenv("CCTV_EPG_URL"))
	if cctvEPG == "" && cfg.PublicBase() != "" {
		cctvEPG = cfg.PublicBase() + "/epg/epg.gz"
	}
	cctvCache := envInt("CCTV_CACHE_MB", cfg.Int("cctv_cache_mb"))
	if cctvCache < 0 {
		cctvCache = 0
	}
	a.CCTV = cctv.NewService(0, cctvPublic, cctvEPG, cctvCache, a.logf)
	a.CCTV.SetMountPath("/ysp")
	a.CCTV.SetDeviceStatePath(filepath.Join(cfg.ConfigDir, ".snapshot", "cctv_device.json"))
	port := config.EnvOr("PORT", strconv.Itoa(cfg.Int("service_port")))
	a.Live = live.NewManager(cfg.LiveManifestPath(), "http://127.0.0.1:"+port)
	a.loadRunState()
	a.result = scanResult(cfg)
	a.addEvent("IPTV-Go 服务已启动（v%s）", Version)
	return a, nil
}

func (a *App) Config() *config.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func (a *App) ReloadConfig() (*config.Config, error) {
	cfg, err := config.Load(a.WorkDir)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.cfg = cfg
	a.mu.Unlock()
	if a.CCTV != nil {
		a.CCTV.SetPublicURL(cfg.CCTVBase())
	}
	return cfg, nil
}

// Start launches background workers. It does not block.
func (a *App) Start(ctx context.Context) {
	if err := a.CCTV.Start(ctx); err != nil {
		a.addEvent("央视频网关启动失败: %v", err)
	}
	go a.sampleLoop(ctx)
	go a.schedLoop(ctx)
	if a.Config().Bool("open_update") && a.Config().Bool("update_startup") {
		a.TriggerUpdate("服务启动")
	}
}

func (a *App) schedLoop(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.checkSchedule()
		}
	}
}

func (a *App) checkSchedule() {
	cfg, err := a.ReloadConfig()
	if err != nil {
		return
	}
	if !cfg.Bool("open_update") {
		return
	}
	now := time.Now()
	a.mu.Lock()
	if a.schedNext.IsZero() {
		a.schedNext = computeNext(cfg, now)
		a.mu.Unlock()
		return
	}
	due := !now.Before(a.schedNext)
	if due {
		a.schedNext = computeNext(cfg, now)
	}
	a.mu.Unlock()
	if due {
		a.TriggerUpdate("定时任务")
	}
}

func (a *App) resetSchedule() {
	a.mu.Lock()
	a.schedNext = time.Time{}
	a.mu.Unlock()
}

// TriggerUpdate starts an asynchronous update if none is running.
func (a *App) TriggerUpdate(reason string) bool {
	a.mu.Lock()
	if a.updating {
		a.pendingUpdate = reason
		a.mu.Unlock()
		return false
	}
	a.updating = true
	now := float64(time.Now().UnixNano()) / 1e9
	a.run = model.RunState{Status: "running", StartedAt: now, Message: reason}
	a.mu.Unlock()
	a.addEvent("开始更新：%s", reason)
	go a.runUpdate(reason)
	return true
}

func (a *App) runUpdate(reason string) {
	defer func() {
		if r := recover(); r != nil {
			a.logf("更新流程异常: %v", r)
			a.finishRun(model.RunState{Status: "failed", Message: fmt.Sprintf("内部错误: %v", r)}, nil)
		}
	}()
	cfg, err := config.Load(a.WorkDir)
	if err != nil {
		a.finishRun(model.RunState{Status: "failed", Message: err.Error()}, nil)
		return
	}
	a.mu.Lock()
	a.cfg = cfg
	a.mu.Unlock()
	eng := engine.New(cfg, a.logf, a.speedf)
	eng.SetCCTVCheck(func(slug string) (bool, string) {
		if !cfg.Bool("cctv_health_check") {
			return true, ""
		}
		return a.CCTV.CheckLite(slug)
	})
	rep, err := eng.Run(context.Background())
	now := float64(time.Now().UnixNano()) / 1e9
	if err != nil {
		a.logf("更新失败: %v", err)
		writeLogLine(cfg.LogDir(), "result.log", "更新失败: "+err.Error())
		a.finishRun(model.RunState{Status: "failed", Message: err.Error()}, nil)
		return
	}
	started := a.runStartedAt()
	st := model.RunState{UpdatedAt: now, DurationSeconds: now - started}
	if rep.Channels == 0 {
		st.Status = "completed_empty"
		st.Message = "没有产出任何可用频道"
	} else {
		st.Status = "completed"
		st.Message = fmt.Sprintf("%d 个频道 / %d 条线路", rep.Channels, rep.URLs)
	}
	if rep.EPGError != "" {
		st.Message += "（EPG 异常）"
	}
	writeLogLine(cfg.LogDir(), "result.log", fmt.Sprintf("更新完成：%d 个频道 / %d 条线路 / %d 组，耗时 %.1fs", rep.Channels, rep.URLs, rep.Groups, rep.Duration.Seconds()))
	a.finishRun(st, rep.Result)
	a.addEvent("更新完成：%d 个频道 / %d 条线路，耗时 %.1fs", rep.Channels, rep.URLs, rep.Duration.Seconds())
}

func (a *App) runStartedAt() float64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.run.StartedAt > 0 {
		return a.run.StartedAt
	}
	return float64(time.Now().UnixNano()) / 1e9
}

func (a *App) finishRun(st model.RunState, res *model.ResultStats) {
	a.mu.Lock()
	a.updating = false
	st.StartedAt = a.run.StartedAt
	a.run = st
	if res != nil {
		a.result = *res
	}
	pending := a.pendingUpdate
	a.pendingUpdate = ""
	a.mu.Unlock()
	a.saveRunState()
	if pending != "" {
		a.addEvent("继续执行排队更新：%s", pending)
		a.TriggerUpdate(pending)
	}
}

// ApplyConfig validates and saves panel edits, then triggers an update. When
// an update is already running the new config is applied right after it ends
// so the saved scheme always takes effect without a second manual save.
func (a *App) ApplyConfig(values map[string]string) (bool, error) {
	cfg := a.Config()
	merged := map[string]string{}
	for k, v := range cfg.Values {
		merged[k] = v
	}
	for k, v := range values {
		merged[k] = v
	}
	clean, err := config.Validate(merged)
	if err != nil {
		return false, err
	}
	if err := config.WriteUser(cfg, clean); err != nil {
		return false, err
	}
	_, _ = a.ReloadConfig()
	a.resetSchedule()
	started := a.TriggerUpdate("保存配置")
	return !started, nil
}

// ResetConfig removes user_config.ini and triggers an update.
func (a *App) ResetConfig() error {
	cfg := a.Config()
	if err := os.Remove(cfg.UserPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	_, _ = a.ReloadConfig()
	a.resetSchedule()
	a.TriggerUpdate("恢复默认配置")
	return nil
}

// Restart reloads config and triggers an update.
func (a *App) Restart() {
	_, _ = a.ReloadConfig()
	a.resetSchedule()
	a.TriggerUpdate("面板重启")
}

func (a *App) logf(format string, args ...any) {
	writeLogLine(a.Config().LogDir(), "log.txt", fmt.Sprintf(format, args...))
}

func (a *App) speedf(format string, args ...any) {
	writeLogLine(a.Config().LogDir(), "speed.log", fmt.Sprintf(format, args...))
}

func (a *App) addEvent(format string, args ...any) {
	ev := model.RuntimeEvent{Time: float64(time.Now().UnixNano()) / 1e9, Text: fmt.Sprintf(format, args...)}
	a.mu.Lock()
	a.events = append([]model.RuntimeEvent{ev}, a.events...)
	if len(a.events) > 40 {
		a.events = a.events[:40]
	}
	a.mu.Unlock()
}

func (a *App) runStatePath() string {
	return filepath.Join(a.Config().OutputDir, ".run_state.json")
}

func (a *App) loadRunState() {
	data, err := os.ReadFile(a.runStatePath())
	if err != nil {
		return
	}
	var st model.RunState
	if json.Unmarshal(data, &st) == nil {
		if st.Status == "running" {
			st.Status = "failed"
			st.Message = "上次运行被中断"
		}
		a.run = st
	}
}

func (a *App) saveRunState() {
	a.mu.Lock()
	data, _ := json.MarshalIndent(a.run, "", "  ")
	path := filepath.Join(a.cfg.OutputDir, ".run_state.json")
	a.mu.Unlock()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}

func writeLogLine(dir, name, msg string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	path := filepath.Join(dir, name)
	if st, err := os.Stat(path); err == nil && st.Size() > 2<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "[%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), msg)
}

func envInt(name string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
