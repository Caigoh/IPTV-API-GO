// Package sources parses channel templates, alias rules, local lists,
// whitelists and remote subscription feeds.
package sources

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/model"
)

// Entry is a raw channel/URL pair from a list or playlist.
type Entry struct {
	Name    string
	URL     string
	Source  string
	Headers map[string]string
}

// LoadTemplate parses the user_demo.txt template.
func LoadTemplate(path string) (*model.Template, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	t := model.NewTemplate()
	group := "未分类"
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.Contains(line, "#genre#") {
			parts := strings.SplitN(line, ",", 2)
			g := strings.TrimSpace(parts[0])
			if g != "" {
				group = g
			}
			continue
		}
		// Template lines may carry a comma-separated display name, keep the name only.
		name := strings.TrimSpace(strings.SplitN(line, ",", 2)[0])
		if name == "" {
			continue
		}
		t.Add(group, name)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if t.IsEmpty() {
		return nil, fmt.Errorf("模板 %s 没有可用频道", path)
	}
	return t, nil
}

type regexRule struct {
	target string
	re     *regexp.Regexp
}

// Resolver maps upstream channel names to template channel names.
type Resolver struct {
	tmpl  *model.Template
	byLow map[string]*model.Channel
	exact map[string]string
	rules []regexRule
}

// LoadAlias reads alias.txt; malformed regex lines are ignored.
func LoadAlias(path string) *Resolver {
	r := &Resolver{exact: map[string]string{}}
	f, err := os.Open(path)
	if err != nil {
		return r
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) < 2 {
			continue
		}
		target := strings.TrimSpace(parts[0])
		for _, raw := range parts[1:] {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			if strings.HasPrefix(raw, "re:") {
				re, err := regexp.Compile("(?i)" + strings.TrimPrefix(raw, "re:"))
				if err == nil {
					r.rules = append(r.rules, regexRule{target: target, re: re})
				}
			} else {
				r.exact[strings.ToLower(raw)] = target
			}
		}
	}
	return r
}

// Bind attaches a template to the resolver and prepares direct lookups.
func (r *Resolver) Bind(t *model.Template) {
	r.tmpl = t
	r.byLow = make(map[string]*model.Channel, len(t.Channels))
	for _, ch := range t.Channels {
		r.byLow[strings.ToLower(strings.TrimSpace(ch.Name))] = ch
	}
}

// Resolve returns the template channel for an upstream name.
func (r *Resolver) Resolve(name string) *model.Channel {
	name = strings.TrimSpace(name)
	if name == "" || r.tmpl == nil {
		return nil
	}
	if ch := r.byLow[strings.ToLower(name)]; ch != nil {
		return ch
	}
	low := strings.ToLower(name)
	if target, ok := r.exact[low]; ok {
		return r.byLow[strings.ToLower(target)]
	}
	for _, rule := range r.rules {
		if rule.re.MatchString(name) {
			if ch := r.byLow[strings.ToLower(rule.target)]; ch != nil {
				return ch
			}
		}
	}
	return nil
}

// IsTemplateName reports whether a display name is already a template channel.
func (r *Resolver) IsTemplateName(name string) bool {
	_, ok := r.byLow[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

// ReadLines returns non-empty, non-comment lines from path.
func ReadLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		out = append(out, line)
	}
	return out, sc.Err()
}

// LoadLocal parses config/local.txt (name,url per line).
func LoadLocal(path string) []Entry {
	lines, err := ReadLines(path)
	if err != nil {
		return nil
	}
	out := make([]Entry, 0, len(lines))
	for _, line := range lines {
		name, u := splitPair(line)
		if u != "" {
			out = append(out, Entry{Name: name, URL: u, Source: "local"})
		}
	}
	return out
}

// LoadWhitelist parses whitelist.txt. A line may be "name,url" or just a URL
// (global whitelist applied to every channel).
func LoadWhitelist(path string) []Entry {
	lines, err := ReadLines(path)
	if err != nil {
		return nil
	}
	out := make([]Entry, 0, len(lines))
	for _, line := range lines {
		name, u := splitPair(line)
		if u == "" {
			continue
		}
		out = append(out, Entry{Name: name, URL: u, Source: "whitelist"})
	}
	return out
}

// LoadWhitelistKeywords returns keywords for blacklist.txt.
func LoadKeywords(path string) []string {
	lines, err := ReadLines(path)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if k := strings.TrimSpace(strings.SplitN(line, ",", 2)[0]); k != "" {
			out = append(out, k)
		}
	}
	return out
}

func splitPair(line string) (string, string) {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") || strings.HasPrefix(line, "rtmp://") || strings.HasPrefix(line, "rtsp://") {
		return "", line
	}
	idx := strings.Index(line, ",")
	if idx < 0 {
		return "", ""
	}
	name := strings.TrimSpace(line[:idx])
	u := strings.TrimSpace(line[idx+1:])
	return name, u
}

var attrRe = regexp.MustCompile(`([A-Za-z0-9_-]+)="([^"]*)"`)

// ParseList parses M3U or TXT content into entries.
func ParseList(data []byte) []Entry {
	text := strings.TrimPrefix(string(data), "\ufeff")
	if strings.Contains(text, "#EXTINF") || strings.Contains(text, "#EXTM3U") {
		return parseM3U(text)
	}
	var out []Entry
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") || strings.Contains(line, "#genre#") {
			continue
		}
		name, u := splitPair(line)
		if u == "" {
			continue
		}
		out = append(out, Entry{Name: name, URL: u})
	}
	return out
}

func parseM3U(text string) []Entry {
	var out []Entry
	var pending *Entry
	globalHeaders := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#EXTM3U") {
			parseHeadersInto(line, globalHeaders)
			continue
		}
		if strings.HasPrefix(line, "#EXTINF") {
			name := ""
			if idx := strings.LastIndex(line, ","); idx >= 0 {
				name = strings.TrimSpace(line[idx+1:])
			}
			attrs := attrRe.FindAllStringSubmatch(line, -1)
			h := map[string]string{}
			for k, v := range globalHeaders {
				h[k] = v
			}
			for _, m := range attrs {
				k := strings.ToLower(m[1])
				if k == "tvg-name" && name == "" {
					name = strings.TrimSpace(m[2])
				}
				if strings.HasPrefix(k, "http-") {
					hn := strings.TrimPrefix(k, "http-")
					switch hn {
					case "user-agent":
						h["User-Agent"] = m[2]
					case "referrer", "referer":
						h["Referer"] = m[2]
					}
				}
			}
			pending = &Entry{Name: name, Headers: h}
			continue
		}
		if strings.HasPrefix(line, "#EXTVLCOPT:") {
			if pending != nil {
				opt := strings.TrimSpace(strings.TrimPrefix(line, "#EXTVLCOPT:"))
				k, v, ok := strings.Cut(opt, "=")
				if ok {
					switch strings.ToLower(strings.TrimSpace(k)) {
					case "http-user-agent":
						pending.Headers["User-Agent"] = strings.TrimSpace(v)
					case "http-referrer", "http-referer":
						pending.Headers["Referer"] = strings.TrimSpace(v)
					}
				}
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if pending != nil {
			pending.URL = strings.TrimSpace(strings.Fields(line)[0])
			if pending.Name == "" {
				pending.Name = pending.URL
			}
			out = append(out, *pending)
			pending = nil
		}
	}
	return out
}

func parseHeadersInto(line string, dst map[string]string) {
	for _, m := range attrRe.FindAllStringSubmatch(line, -1) {
		k := strings.ToLower(m[1])
		switch k {
		case "http-user-agent":
			dst["User-Agent"] = m[2]
		case "http-referrer", "http-referer":
			dst["Referer"] = m[2]
		}
	}
}

// FetchSubscriptions downloads subscribe.txt feeds concurrently and returns
// entries in feed order. Errors are reported through logf without aborting.
func FetchSubscriptions(ctx context.Context, cfg *config.Config, logf func(string, ...any)) []Entry {
	lines, err := ReadLines(cfg.ConfigFile("subscribe.txt"))
	if err != nil {
		return nil
	}
	var urls []string
	for _, line := range lines {
		u := strings.TrimSpace(strings.SplitN(line, ",", 2)[0])
		if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			urls = append(urls, u)
		}
	}
	if len(urls) == 0 {
		return nil
	}
	timeout := time.Duration(cfg.Int("request_timeout")) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	client := NewHTTPClient(cfg, timeout)
	results := make([][]Entry, len(urls))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				logf("订阅源无效 %s: %v", u, err)
				return
			}
			req.Header.Set("User-Agent", cfg.Get("user_agent"))
			resp, err := client.Do(req)
			if err != nil {
				logf("订阅源拉取失败 %s: %v", u, err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				logf("订阅源返回 %d: %s", resp.StatusCode, u)
				return
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
			if err != nil {
				logf("订阅源读取失败 %s: %v", u, err)
				return
			}
			entries := ParseList(data)
			for j := range entries {
				entries[j].Source = "subscribe"
			}
			results[i] = entries
			logf("订阅源 %s 获取 %d 条", shortURL(u), len(entries))
		}(i, u)
	}
	wg.Wait()
	var out []Entry
	for _, r := range results {
		out = append(out, r...)
	}
	return out
}

// NewHTTPClient builds an HTTP client honoring timeout and http_proxy.
func NewHTTPClient(cfg *config.Config, timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		DisableCompression:    false,
	}
	if p := strings.TrimSpace(cfg.Get("http_proxy")); p != "" {
		if pu, err := url.Parse(p); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

func shortURL(u string) string {
	if len(u) <= 72 {
		return u
	}
	return u[:69] + "..."
}
