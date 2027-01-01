// Package panel serves the embedded web UI, JSON API, playlist endpoints and
// authentication for the Go rewrite.
package panel

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Caigoh/IPTV-API-GO/internal/app"
	"github.com/Caigoh/IPTV-API-GO/web"
)

type Server struct {
	app    *app.App
	mux    *http.ServeMux
	secret []byte
}

type fileDef struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Desc  string `json:"desc"`
}

var allowedFiles = []fileDef{
	{"user_demo.txt", "频道模板", "按「分类,#genre#」分组，下面每行一个频道名；结果按这里的顺序和分组输出"},
	{"subscribe.txt", "订阅源", "每行一个订阅链接（M3U/TXT），面板与自动更新都会读取"},
	{"local.txt", "本地源", "每行「频道名,播放地址」，作为高优先级本地候选"},
	{"whitelist.txt", "白名单", "每行「频道名,播放地址」或单独播放地址；普通白名单线路跳过测速并置顶，央视频网关地址（/ysp/ 或旧 :8768）转内置检测后置顶"},
	{"blacklist.txt", "黑名单", "每行一个关键字，播放地址命中任一关键字即丢弃"},
	{"epg.txt", "EPG 源", "每行一个 XMLTV 地址，合并后过滤为模板频道"},
	{"alias.txt", "频道别名", "每行「模板频道名,别名1,别名2,re:正则」用于把上游频道名映射到模板"},
}

func New(a *app.App) (*Server, error) {
	s := &Server{app: a, mux: http.NewServeMux()}
	if err := s.loadSecret(); err != nil {
		return nil, err
	}
	s.routes()
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	sub, _ := fs.Sub(web.Static, "static")
	fileServer := http.FileServer(http.FS(sub))
	s.mux.Handle("/static/", http.StripPrefix("/static/", noCache(fileServer)))
	s.mux.HandleFunc("/{$}", s.handleIndex)
	s.mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })

	// Public output endpoints used by TV clients.
	s.mux.HandleFunc("/m3u", func(w http.ResponseWriter, r *http.Request) {
		s.serveFile(w, r, s.app.Config().ResultM3UPath(), "application/vnd.apple.mpegurl; charset=utf-8")
	})
	s.mux.HandleFunc("/txt", func(w http.ResponseWriter, r *http.Request) {
		s.serveFile(w, r, s.app.Config().ResultTXTPath(), "text/plain; charset=utf-8")
	})
	s.mux.HandleFunc("/epg/epg.gz", func(w http.ResponseWriter, r *http.Request) {
		s.serveFile(w, r, s.app.Config().EPGPath(), "application/gzip")
	})
	s.mux.HandleFunc("/content", func(w http.ResponseWriter, r *http.Request) {
		s.serveFile(w, r, s.app.Config().ResultM3UPath(), "application/vnd.apple.mpegurl; charset=utf-8")
	})
	s.mux.HandleFunc("/log/result", func(w http.ResponseWriter, r *http.Request) {
		s.serveFile(w, r, s.app.LogFile("result"), "text/plain; charset=utf-8")
	})
	// Embedded CCTV gateway on the same port under /ysp/ (public, no panel login).
	s.mux.HandleFunc("/ysp", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ysp/", http.StatusFound)
	})
	s.mux.Handle("/ysp/", http.StripPrefix("/ysp", noCache(s.app.CCTV.Handler())))
	// Tiered line proxy used by the "三档做线路" output mode.
	s.mux.Handle("/live/", noCache(s.app.Live))

	// Auth endpoints (public).
	s.mux.HandleFunc("/api/login", s.handleLogin)
	s.mux.HandleFunc("/api/session", s.handleSession)
	s.mux.HandleFunc("/api/logout", s.handleLogout)

	// Authenticated API endpoints.
	s.api("/api/state", s.handleState)
	s.api("/api/config", s.handleConfig)
	s.api("/api/config/reset", s.handleConfigReset)
	s.api("/api/files", s.handleFiles)
	s.api("/api/file", s.handleFile)
	s.api("/api/logs", s.handleLogs)
	s.api("/api/update", s.handleUpdate)
	s.api("/api/restart", s.handleRestart)
	s.api("/api/password", s.handlePassword)
	s.api("/api/ysp/overview", s.handleYspOverview)
	s.api("/api/ysp/diag", s.handleYspDiag)
	s.api("/api/ysp/check", s.handleYspCheck)
}

func (s *Server) api(path string, h http.HandlerFunc) {
	s.mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "未登录或登录已失效"})
			return
		}
		h(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	return dec.Decode(dst)
}

func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := web.Static.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "index.html missing", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, path, ctype string) {
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.Error(w, "not found", 404)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f)
}

func requestBase(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if xf := r.Header.Get("X-Forwarded-Proto"); xf != "" {
		scheme = strings.TrimSpace(strings.Split(xf, ",")[0])
	}
	host := r.Host
	if host == "" {
		host = "127.0.0.1"
	}
	return scheme + "://" + host
}

// ---- auth handlers ----

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "请求格式错误"})
		return
	}
	if !s.verifyPassword(req.Password) {
		writeJSON(w, 401, map[string]any{"ok": false, "error": "密码错误"})
		return
	}
	s.setSessionCookie(w)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "authenticated": s.authenticated(r)})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSessionCookie(w)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "请求格式错误"})
		return
	}
	if !s.verifyPassword(req.Old) {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "当前密码不正确"})
		return
	}
	if len(strings.TrimSpace(req.New)) < 4 {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "新密码至少 4 位"})
		return
	}
	if err := s.storePassword(req.New); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "保存密码失败: " + err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "密码已修改"})
}

// ---- panel API ----

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.app.State(requestBase(r)))
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.app.Config().Schema())
	case http.MethodPost:
		var req struct {
			Values map[string]string `json:"values"`
		}
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": "请求格式错误"})
			return
		}
		queued, err := s.app.ApplyConfig(req.Values)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		msg := "已保存，已开始重新生成播放列表"
		if queued {
			msg = "已保存，当前更新完成后会自动重新生成播放列表"
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
	default:
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

func (s *Server) handleConfigReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if err := s.app.ResetConfig(); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "已恢复默认配置并开始更新"})
}

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "files": allowedFiles})
}

func (s *Server) findAllowedFile(name string) (fileDef, bool) {
	name = strings.TrimSpace(name)
	if filepath.Base(name) != name {
		return fileDef{}, false
	}
	for _, d := range allowedFiles {
		if d.Name == name {
			return d, true
		}
	}
	return fileDef{}, false
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	cfg := s.app.Config()
	switch r.Method {
	case http.MethodGet:
		name := r.URL.Query().Get("name")
		def, ok := s.findAllowedFile(name)
		if !ok {
			writeJSON(w, 400, map[string]any{"ok": false, "error": "不允许访问该文件"})
			return
		}
		path := cfg.ConfigFile(def.Name)
		data, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "name": def.Name, "content": string(data), "path": path})
	case http.MethodPost:
		var req struct {
			Name    string `json:"name"`
			Content string `json:"content"`
		}
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": "请求格式错误"})
			return
		}
		def, ok := s.findAllowedFile(req.Name)
		if !ok {
			writeJSON(w, 400, map[string]any{"ok": false, "error": "不允许保存该文件"})
			return
		}
		if err := os.MkdirAll(cfg.ConfigDir, 0o755); err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		path := cfg.ConfigFile(def.Name)
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, []byte(req.Content), 0o644); err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := os.Rename(tmp, path); err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": "已保存"})
	default:
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	content, exists := app.TailLines(s.app.LogFile(name), lines)
	writeJSON(w, 200, map[string]any{"ok": true, "exists": exists, "content": content})
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if !s.app.TriggerUpdate("面板手动更新") {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "已有更新任务在运行，请稍候"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "已开始更新"})
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	s.app.Restart()
	writeJSON(w, 200, map[string]any{"ok": true, "message": "已重新加载配置并开始更新"})
}

// ---- ysp gateway API ----

func (s *Server) handleYspOverview(w http.ResponseWriter, r *http.Request) {
	data := s.app.CCTV.Overview()
	cfg := s.app.Config()
	base := cfg.CCTVBase()
	if base == "" {
		base = strings.TrimRight(requestBase(r), "/") + "/ysp"
	}
	data["public_base"] = base
	data["base"] = base
	data["endpoints"] = map[string]string{
		"root":     base + "/",
		"all_m3u":  base + "/all.m3u",
		"playlist": base + "/<slug>.m3u8",
		"health":   base + "/health",
		"diag":     base + "/diag",
		"proxy":    base + "/proxy.ts",
	}
	if diag, ok := data["diag"].(map[string]any); ok {
		if chs, ok := diag["channels"].([]map[string]any); ok {
			for _, ch := range chs {
				if slug, ok := ch["slug"].(string); ok {
					ch["playlist_url"] = base + "/" + slug + ".m3u8"
				}
			}
		}
	}
	data["settings"] = map[string]any{
		"cctv_cache_mb":        cfg.Int("cctv_cache_mb"),
		"cctv_health_check":    cfg.Bool("cctv_health_check"),
		"public_url":           cfg.Get("public_url"),
		"update_cron":          cfg.Get("update_cron"),
		"update_interval":      cfg.Get("update_interval"),
		"output_urls_limit":    cfg.Int("output_urls_limit"),
		"open_speed_test":      cfg.Bool("open_speed_test"),
		"speed_test_mode":      cfg.Get("speed_test_mode"),
		"ipv_type":             cfg.Get("ipv_type"),
		"ipv_type_prefer":      cfg.Get("ipv_type_prefer"),
		"whitelist_first":      cfg.Bool("whitelist_first"),
		"cctv_unified_path":    "/ysp",
		"single_port_embedded": true,
	}
	writeJSON(w, 200, data)
}

func (s *Server) handleYspDiag(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.app.CCTV.DiagRaw())
}

func (s *Server) handleYspCheck(w http.ResponseWriter, r *http.Request) {
	res, valid := s.app.CCTV.Check(r.URL.Query().Get("slug"))
	status := 200
	if !valid {
		status = 400
	}
	writeJSON(w, status, res)
}
