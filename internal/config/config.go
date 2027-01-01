// Package config loads the INI configuration shared with the legacy IPTV-API
// deployment and exposes schema metadata for the web panel.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Caigoh/IPTV-API-GO/internal/cron"
)

type ItemDef struct {
	Key      string
	Kind     string // boolean | enum | int | float | multi | text
	Default  string
	Choices  []string
	Desc     string
	Unit     string
	Common   bool
	Advanced bool
}

// Defs is the ordered list of configuration items exposed to the panel.
var Defs = []ItemDef{
	{Key: "open_update", Kind: "boolean", Default: "True", Desc: "开启自动更新总开关；关闭后启动更新和定时更新都停止，手动更新仍可用", Common: true},
	{Key: "update_mode", Kind: "enum", Default: "interval", Choices: []string{"interval", "time", "cron"}, Desc: "定时更新模式：interval 按间隔小时，time 按每天时间点，cron 按 Cron 表达式", Common: true},
	{Key: "update_cron", Kind: "text", Default: "0 6,18 * * *", Desc: "Cron 表达式（分 时 日 月 周），仅 update_mode=cron 时生效", Common: true},
	{Key: "update_interval", Kind: "int", Default: "12", Unit: "小时", Desc: "每隔多少小时更新一次，仅 update_mode=interval 时生效", Common: true},
	{Key: "update_times", Kind: "text", Default: "06:00,18:00", Desc: "每天更新时间点，多个用英文逗号分隔，仅 update_mode=time 时生效", Common: true},
	{Key: "update_startup", Kind: "boolean", Default: "True", Desc: "服务启动后立即执行一次更新", Common: true},
	{Key: "open_update_time", Kind: "boolean", Default: "True", Desc: "在结果第一组显示更新时间", Common: true},
	{Key: "update_time_position", Kind: "enum", Default: "top", Choices: []string{"top", "bottom"}, Desc: "更新时间显示位置，需要开启 open_update_time 才能生效", Common: false},
	{Key: "language", Kind: "enum", Default: "zh_CN", Choices: []string{"zh_CN", "en"}, Desc: "系统语言设置（保留兼容）", Common: false},
	{Key: "urls_limit", Kind: "int", Default: "5", Unit: "条/频道", Desc: "旧版兼容别名；实际每个频道输出上限以 output_urls_limit 为准", Common: false},
	{Key: "open_epg", Kind: "boolean", Default: "True", Desc: "采集并生成 XMLTV 电子节目单（epg.gz）", Common: true},
	{Key: "open_speed_test", Kind: "boolean", Default: "True", Desc: "测速通过后才写入最终结果", Common: true},
	{Key: "speed_test_mode", Kind: "enum", Default: "quick", Choices: []string{"quick", "full", "manual"}, Desc: "quick 收满每个频道的目标线路数即停止；full 测完该频道全部候选；manual 仅保留兼容", Common: true},
	{Key: "open_full_speed_test", Kind: "boolean", Default: "False", Desc: "开启全量测速：频道下全部非白名单候选都测速", Common: true},
	{Key: "speed_test_target", Kind: "int", Default: "0", Unit: "条/频道", Desc: "快速测速每个频道的有效结果目标；0 跟随 output_urls_limit", Common: false},
	{Key: "quick_test_target", Kind: "int", Default: "0", Unit: "条/频道", Desc: "快速测速目标别名；非 0 时优先于 speed_test_target", Common: false},
	{Key: "performance_mode", Kind: "enum", Default: "auto", Choices: []string{"auto", "powersave", "balance", "fast"}, Desc: "性能模式：auto 自动，powersave 低并发，balance 平衡，fast 高并发", Common: true},
	{Key: "speed_test_limit", Kind: "int", Default: "24", Unit: "条/频道", Desc: "每个频道最多测速的候选线路数，0 表示不限制", Common: true},
	{Key: "speed_test_timeout", Kind: "int", Default: "8", Unit: "秒", Desc: "单条线路测速超时", Common: false},
	{Key: "request_timeout", Kind: "int", Default: "20", Unit: "秒", Desc: "拉取订阅源和 EPG 的超时时间", Common: false},
	{Key: "speed_test_filter_host", Kind: "boolean", Default: "False", Desc: "测速阶段相同 Host 共用测速结果，减少重复测速", Common: false},
	{Key: "open_filter_resolution", Kind: "boolean", Default: "True", Desc: "按分辨率过滤线路", Common: true},
	{Key: "min_resolution", Kind: "text", Default: "1920x1080", Desc: "允许的最低分辨率，格式 宽x高", Common: true},
	{Key: "max_resolution", Kind: "text", Default: "3840x2160", Desc: "允许的最高分辨率，格式 宽x高", Common: false},
	{Key: "open_filter_speed", Kind: "boolean", Default: "True", Desc: "按测速结果过滤线路", Common: true},
	{Key: "min_speed", Kind: "float", Default: "0.5", Unit: "MiB/s", Desc: "默认最低下载速度", Common: true},
	{Key: "resolution_speed_map", Kind: "text", Default: "1920x1080:0.5,3840x2160:0.8", Desc: "按分辨率覆盖最低速度，格式 分辨率:速度,分辨率:速度", Common: false},
	{Key: "open_supply", Kind: "boolean", Default: "False", Desc: "接口不足时补偿：不符合条件但可能可用的线路降权保留", Common: true},
	{Key: "ipv_type", Kind: "enum", Default: "all", Choices: []string{"all", "ipv4", "ipv6"}, Desc: "接口协议类型：自动（IPv4/IPv6 均可）、仅 IPv4、仅 IPv6", Common: true},
	{Key: "ipv_type_prefer", Kind: "multi", Default: "auto", Choices: []string{"ipv4", "ipv6", "auto"}, Desc: "高级：同类结果内的协议排序偏好，auto 按本机 IPv6 连通性自动排序", Common: false},
	{Key: "location", Kind: "text", Default: "", Desc: "接口归属地偏好，多个关键字用英文逗号分隔（保留兼容）", Common: true},
	{Key: "isp", Kind: "text", Default: "", Desc: "接口运营商偏好，多个关键字用英文逗号分隔（保留兼容）", Common: true},
	{Key: "origin_type_prefer", Kind: "multi", Default: "", Choices: []string{"local", "subscribe"}, Desc: "结果偏好的接口来源顺序；不选表示不指定来源，按测速结果排序", Common: false},
	{Key: "sort_by", Kind: "multi", Default: "speed,resolution", Choices: []string{"speed", "delay", "resolution"}, Desc: "结果排序依据：speed 速率、delay 延迟、resolution 分辨率", Common: true},
	{Key: "output_urls_limit", Kind: "int", Default: "10", Unit: "条/频道", Desc: "每个频道最多写入结果的线路数", Common: true},
	{Key: "output_tier_mode", Kind: "enum", Default: "off", Choices: []string{"off", "lines", "suffix", "group"}, Desc: "分档输出方案：off 不启用（原样合并）；lines 同频道三档代理线路（/live/<频道>/uhd|hd|sd.m3u8，服务端接管并同档位自动切换）；suffix 每档输出为「频道名 [超清/高清/标清]」；group 按「原分组·超清/高清/标清」分组输出", Common: true},
	{Key: "tier_uhd_resolution", Kind: "text", Default: "1920x1080", Desc: "超清档最低分辨率，格式 宽x高", Common: true},
	{Key: "tier_hd_resolution", Kind: "text", Default: "1280x720", Desc: "高清档最低分辨率，低于该值归为标清", Common: true},
	{Key: "open_local", Kind: "boolean", Default: "True", Desc: "读取 config/local.txt 本地源", Common: true},
	{Key: "open_subscribe", Kind: "boolean", Default: "True", Desc: "读取 config/subscribe.txt 订阅源", Common: true},
	{Key: "open_history", Kind: "boolean", Default: "True", Desc: "合并上一次结果作为历史候选", Common: false},
	{Key: "open_filter_ad", Kind: "boolean", Default: "True", Desc: "过滤含广告特征的播放列表", Common: false},
	{Key: "open_headers", Kind: "boolean", Default: "True", Desc: "保留源里的请求头（User-Agent / Referer）", Common: false},
	{Key: "open_auto_disable_source", Kind: "boolean", Default: "False", Desc: "保留兼容：订阅源连续失败后停用", Common: false},
	{Key: "open_realtime_write", Kind: "boolean", Default: "False", Desc: "保留兼容：实时写入结果（Go 版默认原子写入）", Common: true},
	{Key: "open_empty_category", Kind: "boolean", Default: "False", Desc: "保留空分类", Common: false},
	{Key: "open_unmatch_category", Kind: "boolean", Default: "False", Desc: "未匹配频道单独分类写入结果，不参与测速", Common: false},
	{Key: "open_m3u_result", Kind: "boolean", Default: "True", Desc: "生成 M3U 结果文件", Common: false},
	{Key: "open_url_info", Kind: "boolean", Default: "False", Desc: "在结果中附带线路信息", Common: true},
	{Key: "open_stream_screenshot", Kind: "boolean", Default: "False", Desc: "自动截取播放画面（保留兼容；纯 Go 版不依赖 FFmpeg）", Common: true},
	{Key: "stream_screenshot_timeout", Kind: "int", Default: "5", Unit: "秒", Desc: "单接口截图超时（保留兼容）", Common: false},
	{Key: "stream_screenshot_width", Kind: "int", Default: "640", Unit: "像素", Desc: "截图最大宽度（保留兼容）", Common: false},
	{Key: "open_rtmp", Kind: "boolean", Default: "False", Desc: "启用 RTMP 推流（保留兼容；纯 Go 版不含 FFmpeg/nginx）", Common: true},
	{Key: "rtmp_idle_timeout", Kind: "int", Default: "300", Unit: "秒", Desc: "RTMP 空闲停止（保留兼容）", Common: false},
	{Key: "rtmp_max_streams", Kind: "int", Default: "10", Desc: "RTMP 最大并发数（保留兼容）", Common: false},
	{Key: "rtmp_transcode_mode", Kind: "enum", Default: "copy", Choices: []string{"copy", "auto"}, Desc: "RTMP 转码模式（保留兼容）", Common: false},
	{Key: "open_service", Kind: "boolean", Default: "True", Desc: "启用内置 HTTP 服务（面板与 M3U/EPG 同端口）", Common: false},
	{Key: "service_port", Kind: "int", Default: "8080", Desc: "内置 HTTP 服务监听端口（容器内）", Common: false},
	{Key: "public_url", Kind: "text", Default: "", Desc: "对外访问地址，例如 http://example.com:8080；留空则使用当前请求地址", Common: true},
	{Key: "public_scheme", Kind: "enum", Default: "http", Choices: []string{"http", "https"}, Desc: "旧版公网协议，仅在 public_url 留空时作为兼容参考", Common: false},
	{Key: "public_domain", Kind: "text", Default: "127.0.0.1", Desc: "旧版公网 Host，仅在 public_url 留空时作为兼容参考", Common: false},
	{Key: "cdn_url", Kind: "text", Default: "", Desc: "CDN 代理加速地址（保留兼容）", Common: false},
	{Key: "source_file", Kind: "text", Default: "config/user_demo.txt", Desc: "频道模板路径（相对 APP_WORKDIR）", Common: true},
	{Key: "final_file", Kind: "text", Default: "output/result.txt", Desc: "TXT 结果输出路径", Common: false},
	{Key: "time_zone", Kind: "text", Default: "Asia/Shanghai", Desc: "定时更新与更新时间显示所用时区", Common: false},
	{Key: "logo_url", Kind: "text", Default: "https://www.xn--rgv465a.top/tvlogo", Desc: "台标前缀，M3U 中拼接 频道名.png", Common: false},
	{Key: "logo_type", Kind: "enum", Default: "png", Choices: []string{"png", "jpg", "jpeg"}, Desc: "台标扩展名", Common: false},
	{Key: "open_subscribe_logo", Kind: "boolean", Default: "True", Desc: "优先使用订阅源 m3u 自带的 tvg-logo 台标", Common: false},
	{Key: "user_agent", Kind: "text", Default: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0 Safari/537.36", Desc: "拉取订阅与探测线路时的默认 User-Agent", Common: false},
	{Key: "http_proxy", Kind: "text", Default: "", Desc: "拉取订阅源时使用的 HTTP 代理，留空直连", Common: false},
	{Key: "local_num", Kind: "int", Default: "0", Desc: "每个频道使用的本地源数量上限，0 不限制", Common: false},
	{Key: "subscribe_num", Kind: "int", Default: "0", Desc: "每个频道使用的订阅源数量上限，0 不限制", Common: false},
	{Key: "open_subscribe_epg", Kind: "boolean", Default: "False", Desc: "保留兼容：订阅源 EPG 提取", Common: false},
	{Key: "open_request", Kind: "boolean", Default: "False", Desc: "保留兼容：请求源方式", Common: false},
	{Key: "open_use_cache", Kind: "boolean", Default: "True", Desc: "保留兼容：使用测速缓存", Common: false},
	{Key: "whitelist_first", Kind: "boolean", Default: "True", Desc: "白名单线路置顶且跳过测速", Common: true},
	{Key: "cctv_cache_mb", Kind: "int", Default: "32", Unit: "MB", Desc: "央视频网关分片内存缓存上限，0 表示关闭缓存", Common: false},
	{Key: "cctv_health_check", Kind: "boolean", Default: "True", Desc: "更新时检测央视频网关线路可用性，失效线路不置顶", Common: false},
}

var defByKey = func() map[string]ItemDef {
	m := make(map[string]ItemDef, len(Defs))
	for _, d := range Defs {
		m[d.Key] = d
	}
	return m
}()

type Config struct {
	WorkDir    string
	ConfigDir  string
	OutputDir  string
	ConfigPath string
	UserPath   string
	Base       map[string]string // config.ini (also includes built-in defaults)
	Values     map[string]string // Base overridden by user_config.ini
	HasUser    bool
}

func EnvOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// Load reads config.ini and user_config.ini under workDir/config.
func Load(workDir string) (*Config, error) {
	if workDir == "" {
		workDir = EnvOr("APP_WORKDIR", "/iptv-go")
	}
	abs, err := filepath.Abs(workDir)
	if err == nil {
		workDir = abs
	}
	c := &Config{
		WorkDir:    workDir,
		ConfigDir:  EnvOr("CONFIG_DIR", filepath.Join(workDir, "config")),
		OutputDir:  EnvOr("OUTPUT_DIR", filepath.Join(workDir, "output")),
		ConfigPath: filepath.Join(EnvOr("CONFIG_DIR", filepath.Join(workDir, "config")), "config.ini"),
		UserPath:   filepath.Join(EnvOr("CONFIG_DIR", filepath.Join(workDir, "config")), "user_config.ini"),
		Base:       map[string]string{},
		Values:     map[string]string{},
	}
	for _, d := range Defs {
		c.Base[d.Key] = d.Default
		c.Values[d.Key] = d.Default
	}
	base, err := parseINI(c.ConfigPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取 config.ini: %w", err)
	}
	for k, v := range base {
		c.Base[k] = v
		c.Values[k] = v
	}
	user, err := parseINI(c.UserPath)
	if err == nil {
		c.HasUser = true
		for k, v := range user {
			c.Values[k] = v
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取 user_config.ini: %w", err)
	}
	return c, nil
}

func parseINI(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "[") {
			continue
		}
		idx := strings.Index(line, "=")
		if idx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		out[key] = val
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Config) Get(key string) string { return c.Values[key] }

func (c *Config) Bool(key string) bool {
	v := strings.ToLower(strings.TrimSpace(c.Values[key]))
	return v == "true" || v == "1" || v == "yes" || v == "on"
}

func (c *Config) Int(key string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(c.Values[key]))
	if v == 0 {
		if d, ok := defByKey[key]; ok {
			if dv, err := strconv.Atoi(d.Default); err == nil && strings.TrimSpace(c.Values[key]) == "" {
				return dv
			}
		}
	}
	return v
}

func (c *Config) Float(key string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(c.Values[key]), 64)
	if strings.TrimSpace(c.Values[key]) == "" {
		if d, ok := defByKey[key]; ok {
			dv, _ := strconv.ParseFloat(d.Default, 64)
			return dv
		}
	}
	return v
}

// PublicBase returns the configured public URL without a trailing slash.
func (c *Config) PublicBase() string {
	return strings.TrimRight(strings.TrimSpace(c.Values["public_url"]), "/")
}

// CCTVBase returns the unified public base URL of the CCTV gateway.
func (c *Config) CCTVBase() string {
	if b := c.PublicBase(); b != "" {
		return b + "/ysp"
	}
	return ""
}

// ParseList splits a comma-separated config value into lower-case tokens.
func (c *Config) ParseList(key string) []string {
	raw := strings.TrimSpace(c.Values[key])
	if raw == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		v := strings.ToLower(strings.TrimSpace(part))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// TemplateFile resolves source_file to an absolute path.
func (c *Config) TemplateFile() string {
	v := strings.TrimSpace(c.Values["source_file"])
	if v == "" {
		v = "config/user_demo.txt"
	}
	return c.resolveConfigRelative(v)
}

func (c *Config) resolveConfigRelative(v string) string {
	v = filepath.ToSlash(v)
	if strings.HasPrefix(v, "config/") {
		return filepath.Join(c.ConfigDir, strings.TrimPrefix(v, "config/"))
	}
	if filepath.IsAbs(v) {
		return v
	}
	return filepath.Join(c.WorkDir, v)
}

func (c *Config) ConfigFile(name string) string { return filepath.Join(c.ConfigDir, name) }

// FinalTXTPath returns the TXT output path.
func (c *Config) FinalTXTPath() string {
	v := strings.TrimSpace(c.Values["final_file"])
	if v == "" {
		v = "output/result.txt"
	}
	v = filepath.ToSlash(v)
	if strings.HasPrefix(v, "output/") {
		return filepath.Join(c.OutputDir, strings.TrimPrefix(v, "output/"))
	}
	if filepath.IsAbs(v) {
		return v
	}
	return filepath.Join(c.WorkDir, v)
}

func (c *Config) FinalM3UPath() string {
	return filepath.Join(c.OutputDir, "result.m3u")
}

// Snapshot paths keep the last good playlist across restarts while output is
// a fresh in-memory tmpfs and the first update is still running.
func (c *Config) SnapshotM3UPath() string {
	return filepath.Join(c.ConfigDir, ".snapshot", "result.m3u")
}

func (c *Config) SnapshotTXTPath() string {
	return filepath.Join(c.ConfigDir, ".snapshot", "result.txt")
}

// ResultM3UPath returns the live playlist, or the previous snapshot before
// the first update writes a new one.
// LiveManifestPath stores tier pools used by the /live/ line proxy.
func (c *Config) LiveManifestPath() string {
	return filepath.Join(c.ConfigDir, ".snapshot", "live.json")
}

func (c *Config) ResultM3UPath() string {
	p := c.FinalM3UPath()
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if _, err := os.Stat(c.SnapshotM3UPath()); err == nil {
		return c.SnapshotM3UPath()
	}
	return p
}

func (c *Config) ResultTXTPath() string {
	p := c.FinalTXTPath()
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if _, err := os.Stat(c.SnapshotTXTPath()); err == nil {
		return c.SnapshotTXTPath()
	}
	return p
}

func (c *Config) EPGPath() string { return filepath.Join(c.OutputDir, "epg.gz") }

func (c *Config) LogDir() string { return filepath.Join(c.OutputDir, "logs") }

// ItemSchema is one config field returned by GET /api/config.
type ItemSchema struct {
	Key     string   `json:"key"`
	Kind    string   `json:"kind"`
	Value   string   `json:"value"`
	Default string   `json:"default"`
	Choices []string `json:"choices,omitempty"`
	Desc    string   `json:"desc"`
	Unit    string   `json:"unit,omitempty"`
}

// Schema returns the payload consumed by the existing panel frontend.
func (c *Config) Schema() map[string]any {
	items := make([]ItemSchema, 0, len(Defs))
	common := make([]string, 0, 16)
	for _, d := range Defs {
		val := c.Values[d.Key]
		def := c.Base[d.Key]
		if def == "" {
			def = d.Default
		}
		it := ItemSchema{Key: d.Key, Kind: d.Kind, Value: val, Default: def, Choices: d.Choices, Desc: d.Desc, Unit: d.Unit}
		items = append(items, it)
		if d.Common {
			common = append(common, d.Key)
		}
	}
	return map[string]any{
		"ok":            true,
		"items":         items,
		"common_keys":   common,
		"template_path": c.TemplateFile(),
	}
}

// Validate checks values submitted by the panel and returns normalized values.
func Validate(values map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range values {
		v = strings.TrimSpace(v)
		key := strings.ToLower(strings.TrimSpace(k))
		if _, ok := defByKey[key]; !ok {
			continue
		}
		out[key] = v
	}
	merged := map[string]string{}
	for _, d := range Defs {
		merged[d.Key] = d.Default
	}
	for k, v := range out {
		merged[k] = v
	}
	enumCheck := func(key string, allowed ...string) error {
		for _, v := range allowed {
			if merged[key] == v {
				return nil
			}
		}
		return fmt.Errorf("%s 的取值无效: %q", key, merged[key])
	}
	if err := enumCheck("update_mode", "interval", "time", "cron"); err != nil {
		return nil, err
	}
	if err := enumCheck("ipv_type", "ipv4", "ipv6", "all"); err != nil {
		return nil, err
	}
	if err := enumCheck("performance_mode", "auto", "powersave", "balance", "balanced", "fast"); err != nil {
		return nil, err
	}
	if err := enumCheck("speed_test_mode", "quick", "full", "manual"); err != nil {
		return nil, err
	}
	if err := enumCheck("update_time_position", "top", "bottom"); err != nil {
		return nil, err
	}
	if err := enumCheck("language", "zh_CN", "en"); err != nil {
		return nil, err
	}
	if err := enumCheck("public_scheme", "http", "https"); err != nil {
		return nil, err
	}
	if err := enumCheck("logo_type", "png", "jpg", "jpeg"); err != nil {
		return nil, err
	}
	if err := enumCheck("rtmp_transcode_mode", "copy", "auto"); err != nil {
		return nil, err
	}
	if merged["update_mode"] == "cron" && !cron.Valid(merged["update_cron"]) {
		return nil, fmt.Errorf("update_cron 不是有效的 5 段 Cron 表达式")
	}
	if iv, err := strconv.Atoi(merged["update_interval"]); err != nil || iv < 1 || iv > 168 {
		return nil, fmt.Errorf("update_interval 应为 1-168 的整数")
	}
	if merged["update_times"] != "" {
		for _, t := range strings.Split(merged["update_times"], ",") {
			if !validHHMM(strings.TrimSpace(t)) {
				return nil, fmt.Errorf("update_times 中的 %q 不是 HH:MM 格式", t)
			}
		}
	}
	if !validRes(merged["min_resolution"]) || !validRes(merged["max_resolution"]) {
		return nil, fmt.Errorf("分辨率格式应为 宽x高，例如 1920x1080")
	}
	if !validRes(merged["tier_uhd_resolution"]) || !validRes(merged["tier_hd_resolution"]) {
		return nil, fmt.Errorf("分档分辨率格式应为 宽x高，例如 1920x1080")
	}
	if err := enumCheck("output_tier_mode", "off", "lines", "suffix", "group"); err != nil {
		return nil, err
	}
	for _, k := range []string{"speed_test_limit", "speed_test_timeout", "request_timeout", "output_urls_limit", "service_port", "local_num", "subscribe_num", "urls_limit", "speed_test_target", "quick_test_target", "stream_screenshot_timeout", "stream_screenshot_width", "rtmp_idle_timeout", "rtmp_max_streams", "cctv_cache_mb"} {
		n, err := strconv.Atoi(merged[k])
		if err != nil || n < 0 || (k == "request_timeout" || k == "speed_test_timeout" || k == "stream_screenshot_timeout") && n == 0 || k == "output_urls_limit" && n == 0 || k == "service_port" && (n < 1 || n > 65535) {
			return nil, fmt.Errorf("%s 的数值无效: %q", k, merged[k])
		}
	}
	if f, err := strconv.ParseFloat(merged["min_speed"], 64); err != nil || f < 0 {
		return nil, fmt.Errorf("min_speed 应为非负数字")
	}
	if merged["sort_by"] != "" {
		for _, s := range strings.Split(merged["sort_by"], ",") {
			s = strings.TrimSpace(s)
			if s != "speed" && s != "delay" && s != "resolution" {
				return nil, fmt.Errorf("sort_by 仅支持 speed,delay,resolution")
			}
		}
	}
	if merged["ipv_type_prefer"] != "" {
		for _, s := range strings.Split(merged["ipv_type_prefer"], ",") {
			s = strings.TrimSpace(s)
			if s != "ipv4" && s != "ipv6" && s != "auto" {
				return nil, fmt.Errorf("ipv_type_prefer 仅支持 ipv4,ipv6,auto")
			}
		}
	}
	if merged["origin_type_prefer"] != "" {
		for _, s := range strings.Split(merged["origin_type_prefer"], ",") {
			s = strings.TrimSpace(s)
			if s != "local" && s != "subscribe" {
				return nil, fmt.Errorf("origin_type_prefer 仅支持 local,subscribe")
			}
		}
	}
	return out, nil
}

func validHHMM(s string) bool {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	return err1 == nil && err2 == nil && h >= 0 && h <= 23 && m >= 0 && m <= 59
}

func validRes(s string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "x")
	if len(parts) != 2 {
		return false
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	return err1 == nil && err2 == nil && w > 0 && h > 0
}

// WriteUser writes values to config/user_config.ini in a stable order.
func WriteUser(c *Config, values map[string]string) error {
	if err := os.MkdirAll(c.ConfigDir, 0o755); err != nil {
		return err
	}
	all := map[string]string{}
	for k, v := range c.Values {
		all[k] = v
	}
	for k, v := range values {
		all[strings.ToLower(strings.TrimSpace(k))] = v
	}
	keys := make([]string, 0, len(all))
	for k := range all {
		if _, ok := defByKey[k]; !ok && k != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("# 由 IPTV-API-GO 面板写入，完整保留已识别的兼容配置项。\n[Settings]\n")
	written := map[string]bool{}
	for _, d := range Defs {
		if v, ok := all[d.Key]; ok {
			written[d.Key] = true
			fmt.Fprintf(&b, "%s = %s\n", d.Key, v)
		}
	}
	for _, k := range keys {
		if !written[k] {
			fmt.Fprintf(&b, "%s = %s\n", k, all[k])
		}
	}
	tmp := c.UserPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.UserPath)
}

// ParseResolution parses WxH.
func ParseResolution(s string) (int, int, bool) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "x")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}
