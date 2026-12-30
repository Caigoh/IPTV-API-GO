// Package engine implements the update pipeline: collect candidates, test
// speed/quality, filter and write TXT/M3U/EPG outputs.
package engine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/epg"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
	"github.com/Caigoh/IPTV-API-GO/internal/sources"
)

type Engine struct {
	cfg       *config.Config
	logf      func(string, ...any)
	speedf    func(string, ...any)
	cctvCheck func(slug string) (bool, string)
	cctvSem   chan struct{}
	cctvMu    sync.Mutex
	cctvFails int
}

// SetCCTVCheck installs the gateway availability checker used for built-in
// CCTV candidates during an update.
func (e *Engine) SetCCTVCheck(fn func(slug string) (bool, string)) { e.cctvCheck = fn }

type Report struct {
	Channels int
	URLs     int
	Groups   int
	Duration time.Duration
	EPGError string
	Result   *model.ResultStats
}

func New(cfg *config.Config, logf, speedf func(string, ...any)) *Engine {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if speedf == nil {
		speedf = logf
	}
	return &Engine{cfg: cfg, logf: logf, speedf: speedf, cctvSem: make(chan struct{}, 2)}
}

// Run executes one full refresh. The configuration is loaded fresh so panel
// edits take effect immediately.
func (e *Engine) Run(ctx context.Context) (*Report, error) {
	start := time.Now()
	cfg, err := config.Load(e.cfg.WorkDir)
	if err != nil {
		return nil, err
	}
	e.cfg = cfg
	tmpl, err := sources.LoadTemplate(cfg.TemplateFile())
	if err != nil {
		return nil, fmt.Errorf("加载模板失败: %w", err)
	}
	resolver := sources.LoadAlias(cfg.ConfigFile("alias.txt"))
	resolver.Bind(tmpl)
	e.logf("模板 %s：%d 组 / %d 个频道", cfg.TemplateFile(), len(tmpl.Groups), len(tmpl.Channels))

	e.logf("开始采集本地源、白名单与订阅源…")
	e.collect(ctx, cfg, tmpl, resolver)
	e.logf("候选采集完成，开始测速（并发 8 个频道）…")
	e.testAll(ctx, cfg, tmpl)

	stats, used, err := writeOutputs(cfg, tmpl, e.logf)
	if err != nil {
		return nil, fmt.Errorf("写入结果失败: %w", err)
	}
	rep := &Report{Channels: stats.Channels, URLs: stats.URLs, Groups: stats.Groups, Duration: time.Since(start), Result: stats}
	e.logf("结果已写入：%d 个频道 / %d 条线路 / %d 组，耗时 %.1fs", stats.Channels, stats.URLs, stats.Groups, rep.Duration.Seconds())
	if used == 0 {
		e.logf("警告：所有频道均未产出可用线路")
	}

	if cfg.Bool("open_epg") {
		e.logf("开始更新 EPG…")
		epgCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
		err := epg.Build(epgCtx, cfg, func(name string) bool { return resolver.Resolve(name) != nil }, e.logf)
		cancel()
		if err != nil {
			rep.EPGError = err.Error()
			e.logf("EPG 更新失败（不影响播放列表）: %v", err)
		}
	}
	return rep, nil
}
