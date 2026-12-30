// Package epg fetches XMLTV feeds listed in config/epg.txt and writes a merged,
// gzip-compressed epg.gz containing only channels present in the template.
package epg

import (
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/sources"
)

type wantedFunc func(displayName string) bool

// Build downloads EPG feeds and writes outPath atomically.
func Build(ctx context.Context, cfg *config.Config, wanted wantedFunc, logf func(string, ...any)) error {
	lines, err := sources.ReadLines(cfg.ConfigFile("epg.txt"))
	if err != nil {
		return nil
	}
	var urls []string
	for _, line := range lines {
		u := line
		if !strings.HasPrefix(u, "http") {
			if idx := strings.Index(u, "http"); idx >= 0 {
				u = u[idx:]
			} else {
				continue
			}
		}
		urls = append(urls, strings.TrimSpace(u))
	}
	if len(urls) == 0 {
		return nil
	}
	outPath := cfg.EPGPath()
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmp := outPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	gz, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	defer gz.Close()
	bw := &countingWriter{w: gz}
	head := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<tv generator-info-name="iptv-go">` + "\n"
	if _, err := io.WriteString(bw, head); err != nil {
		f.Close()
		return err
	}
	timeout := time.Duration(cfg.Int("request_timeout")) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	client := sources.NewHTTPClient(cfg, timeout)
	seenChannels := map[string]bool{}
	seenProg := map[string]bool{}
	keptIDs := map[string]bool{}
	totalCh, totalProg, okFeeds := 0, 0, 0
	for _, u := range urls {
		nch, nprog, err := fetchFeed(ctx, client, cfg.Get("user_agent"), u, wanted, keptIDs, seenChannels, seenProg, bw)
		if err != nil {
			logf("EPG 拉取失败 %s: %v", u, err)
			continue
		}
		okFeeds++
		totalCh += nch
		totalProg += nprog
	}
	if _, err := io.WriteString(gz, "</tv>\n"); err != nil {
		f.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		return err
	}
	logf("EPG 合并完成：%d 个源成功，%d 个频道，%d 条节目", okFeeds, totalCh, totalProg)
	return nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func fetchFeed(ctx context.Context, client *http.Client, ua, u string, wanted wantedFunc, kept map[string]bool, seenCh map[string]bool, seenProg map[string]bool, w io.Writer) (int, int, error) {
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, 0, err
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	dec := xml.NewDecoder(io.LimitReader(resp.Body, 64<<20))
	dec.Strict = false
	nch, nprog := 0, 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nch, nprog, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "channel":
			var ch struct {
				ID    string   `xml:"id,attr"`
				Names []string `xml:"display-name"`
				Icon  string   `xml:"icon"`
				IconS string   `xml:"icon-src"`
			}
			if err := dec.DecodeElement(&ch, &se); err != nil {
				return nch, nprog, nil
			}
			ch.ID = strings.TrimSpace(ch.ID)
			if ch.ID == "" || seenCh[ch.ID] {
				continue
			}
			match := kept[ch.ID]
			if !match {
				for _, n := range ch.Names {
					if wanted(strings.TrimSpace(n)) {
						match = true
						break
					}
				}
			}
			if !match {
				continue
			}
			seenCh[ch.ID] = true
			kept[ch.ID] = true
			nch++
			fmt.Fprintf(w, `<channel id="%s">`, esc(ch.ID))
			for _, n := range ch.Names {
				fmt.Fprintf(w, `<display-name>%s</display-name>`, esc(strings.TrimSpace(n)))
			}
			fmt.Fprint(w, "</channel>\n")
		case "programme":
			attrs := attrMap(se.Attr)
			cid := strings.TrimSpace(attrs["channel"])
			if cid == "" || !kept[cid] {
				if err := dec.Skip(); err != nil {
					return nch, nprog, nil
				}
				continue
			}
			var p struct {
				Title    string   `xml:"title"`
				SubTitle string   `xml:"sub-title"`
				Desc     string   `xml:"desc"`
				Category []string `xml:"category"`
			}
			if err := dec.DecodeElement(&p, &se); err != nil {
				return nch, nprog, nil
			}
			key := cid + "|" + attrs["start"] + "|" + p.Title
			if seenProg[key] {
				continue
			}
			seenProg[key] = true
			nprog++
			fmt.Fprintf(w, `<programme start="%s" stop="%s" channel="%s">`, esc(attrs["start"]), esc(attrs["stop"]), esc(cid))
			if p.Title != "" {
				fmt.Fprintf(w, `<title lang="zh">%s</title>`, esc(p.Title))
			}
			if p.SubTitle != "" {
				fmt.Fprintf(w, `<sub-title lang="zh">%s</sub-title>`, esc(p.SubTitle))
			}
			if p.Desc != "" {
				fmt.Fprintf(w, `<desc lang="zh">%s</desc>`, esc(p.Desc))
			}
			for _, c := range p.Category {
				fmt.Fprintf(w, `<category lang="zh">%s</category>`, esc(c))
			}
			fmt.Fprint(w, "</programme>\n")
		default:
			// <tv> root is a container; other elements are skipped.
			if se.Name.Local != "tv" {
				if err := dec.Skip(); err != nil {
					return nch, nprog, nil
				}
			}
		}
	}
	return nch, nprog, nil
}

func attrMap(attrs []xml.Attr) map[string]string {
	m := make(map[string]string, len(attrs))
	for _, a := range attrs {
		m[a.Name.Local] = a.Value
	}
	return m
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
