package cctv

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	bkLiveInfoURL = "https://bkliveinfo.ysp.cctv.cn/"
	bkH264        = "SCgzMDoxMDgwLDYwOjEwODB8MzA6MTA4MCw2MDoxMDgwKQ=="
)

// PlayInfo is the playback information returned by bkliveinfo.
type PlayInfo struct {
	URLs    []string
	Headers map[string]string
	Defn    string
}

var bkClient = &http.Client{
	Timeout:       8 * time.Second,
	Transport:     newCCTVTransport(true),
	CheckRedirect: cctvRedirectPolicy,
}

// FetchPlayInfo requests bkliveinfo with a fresh signed cKey.
func FetchPlayInfo(ctx context.Context, ch *Channel, playbackTime int) (*PlayInfo, error) {
	id, err := strconv.Atoi(ch.ContentID)
	if err != nil {
		return nil, fmt.Errorf("content id invalid: %s", ch.ContentID)
	}
	key := GenerateCKey(id)
	q := url.Values{}
	q.Set("atime", "120")
	q.Set("livepid", ch.LiveID)
	q.Set("cnlid", ch.ContentID)
	q.Set("appVer", ckAppVer)
	q.Set("app_version", "300090")
	q.Set("caplv", "1")
	q.Set("cmd", "2")
	q.Set("defn", ch.Defn)
	q.Set("device", "iPhone")
	q.Set("encryptVer", "4.2")
	q.Set("getpreviewinfo", "0")
	q.Set("hevclv", "0")
	q.Set("lang", "zh-Hans_CN")
	q.Set("livequeue", "0")
	q.Set("logintype", "1")
	q.Set("nettype", "1")
	q.Set("newnettype", "1")
	q.Set("newplatform", strconv.Itoa(ckPlatform))
	q.Set("platform", strconv.Itoa(ckPlatform))
	q.Set("sdtfrom", "v3021")
	q.Set("spacode", "23")
	q.Set("spaudio", "1")
	q.Set("spdemuxer", "6")
	q.Set("spdrm", "2")
	q.Set("spdynamicrange", "1")
	q.Set("spflv", "1")
	q.Set("spflvaudio", "1")
	q.Set("sphdrfps", "60")
	q.Set("sphttps", "1")
	q.Set("spvcode", bkH264)
	q.Set("spvideo", "4")
	q.Set("stream", "1")
	q.Set("system", "1")
	q.Set("sysver", "ios18.2.1")
	q.Set("uhd_flag", "0")
	q.Set("cKey", key.CKey)
	q.Set("guid", key.GUID)
	q.Set("fntick", strconv.FormatInt(key.TS, 10))
	q.Set("flowid", key.FlowID)
	q.Set("playbacktime", strconv.Itoa(playbackTime))
	apiURL := bkLiveInfoURL + "?" + q.Encode()
	var body []byte
	var lastErr error
	// Legacy bk_playurls retries a network failure once after 100ms.
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, e := http.NewRequestWithContext(attemptCtx, http.MethodGet, apiURL, nil)
		if e != nil {
			cancel()
			return nil, e
		}
		req.Header.Set("User-Agent", "qqlive")
		req.Header.Set("Referer", "https://live.cctv.cn/")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("Connection", "keep-alive")
		resp, e := bkClient.Do(req)
		if e != nil {
			cancel()
			lastErr = e
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		cancel()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("bkliveinfo HTTP %d", resp.StatusCode)
		}
		if readErr != nil {
			lastErr = readErr
			continue
		}
		body = data
		lastErr = nil
		break
	}
	if lastErr != nil {
		return nil, lastErr
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("bkliveinfo JSON 解析失败: %w", err)
	}
	if code, ok := jsonNumber(raw["iretcode"]); !ok || code != 0 {
		return nil, fmt.Errorf("iretcode=%v %v", raw["iretcode"], raw["errinfo"])
	}
	var urls []string
	if s, ok := raw["playurl"].(string); ok && s != "" {
		urls = append(urls, s)
	}
	bu := raw["backurl_list"]
	if bu == nil {
		bu = raw["backurlList"]
	}
	if bu == nil {
		bu = raw["backurl"]
	}
	switch v := bu.(type) {
	case []any:
		for _, it := range v {
			switch item := it.(type) {
			case string:
				urls = append(urls, item)
			case map[string]any:
				for _, k := range []string{"url", "playurl"} {
					if str, ok := item[k].(string); ok && str != "" {
						urls = append(urls, str)
						break
					}
				}
			}
		}
	case string:
		for _, str := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == ',' }) {
			urls = append(urls, strings.TrimSpace(str))
		}
	}
	seen := map[string]bool{}
	clean := make([]string, 0, len(urls))
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] || !IsValidMediaURL(u) {
			continue
		}
		seen[u] = true
		clean = append(clean, u)
	}
	if len(clean) == 0 {
		return nil, fmt.Errorf("bkliveinfo 没有返回可用播放地址")
	}
	headers := map[string]string{}
	if hh, ok := raw["http_header"].(map[string]any); ok {
		for k, v := range hh {
			kl := strings.ToLower(k)
			if kl != "uid" && kl != "user-agent" {
				continue
			}
			s, _ := v.(string)
			if s != "" && isPrintableASCII(s) {
				if kl == "uid" {
					headers["UID"] = s
				} else {
					headers["User-Agent"] = s
				}
			}
		}
	}
	return &PlayInfo{URLs: clean, Headers: headers, Defn: ch.Defn}, nil
}

// IsValidMediaURL restricts upstream URLs to CCTV/Yangshipin domains.
func IsValidMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range []string{"cctv.cn", "cctv.com", "cctvpic.com", "citvc.com", "yangshipin.cn", "cntv.cn", "cntv.com"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func isPrintableASCII(s string) bool {
	for _, r := range s {
		if r < 32 || r > 126 {
			return false
		}
	}
	return true
}

func jsonNumber(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		return i, err == nil
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}
