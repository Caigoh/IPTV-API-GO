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

var bkClient = &http.Client{Timeout: 8 * time.Second}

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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bkLiveInfoURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "qqlive")
	req.Header.Set("Accept", "application/json")
	resp, err := bkClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("bkliveinfo HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("bkliveinfo JSON 解析失败: %w", err)
	}
	if code, _ := raw["iretcode"].(float64); int(code) != 0 {
		return nil, fmt.Errorf("iretcode=%v %v", raw["iretcode"], raw["errinfo"])
	}
	var urls []string
	if s, ok := raw["playurl"].(string); ok && s != "" {
		urls = append(urls, s)
	}
	switch bu := raw["backurl_list"].(type) {
	case []any:
		for _, it := range bu {
			switch v := it.(type) {
			case string:
				urls = append(urls, v)
			case map[string]any:
				for _, k := range []string{"url", "playurl"} {
					if s, ok := v[k].(string); ok && s != "" {
						urls = append(urls, s)
						break
					}
				}
			}
		}
	case string:
		for _, s := range strings.FieldsFunc(bu, func(r rune) bool { return r == ';' || r == ',' }) {
			urls = append(urls, strings.TrimSpace(s))
		}
	default:
		for _, k := range []string{"backurlList", "backurl"} {
			if s, ok := raw[k].(string); ok && s != "" {
				urls = append(urls, strings.Split(s, ";")...)
			}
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
