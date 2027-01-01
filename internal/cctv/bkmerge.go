package cctv

import (
	"fmt"
	"strconv"
	"strings"
)

// bkWindowSeg is one segment of the rolling bkliveinfo window. ysp-live keeps
// a 12+ segment merged window across bkliveinfo playinfo refreshes so the
// player does not see a media-sequence jump when the upstream returns a new
// timeshift session (sid/starttime) roughly every 45 seconds.
type bkWindowSeg struct {
	uri   string
	seq   int64
	dur   float64
	pdt   string
	lines []string
}

func parseBKPlaylist(raw, base string) (int64, bool, []bkWindowSeg) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var seq int64
	hasSeq := false
	var parsed []bkWindowSeg
	var tags []string
	dur := 5.0
	pdt := ""
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		switch {
		case strings.HasPrefix(s, "#EXT-X-MEDIA-SEQUENCE:"):
			if v, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(s, "#EXT-X-MEDIA-SEQUENCE:")), 10, 64); err == nil {
				seq, hasSeq = v, true
			}
		case strings.HasPrefix(s, "#EXT-X-PROGRAM-DATE-TIME:"):
			pdt = strings.TrimSpace(strings.TrimPrefix(s, "#EXT-X-PROGRAM-DATE-TIME:"))
			tags = append(tags, s)
		case strings.HasPrefix(s, "#EXTINF:"):
			if v, err := strconv.ParseFloat(strings.TrimSpace(strings.Split(strings.TrimPrefix(s, "#EXTINF:"), ",")[0]), 64); err == nil {
				dur = v
			} else {
				dur = 5.0
			}
			tags = append(tags, s)
		case strings.HasPrefix(s, "#EXT-X-DISCONTINUITY") ||
			strings.HasPrefix(s, "#EXT-X-KEY:") ||
			strings.HasPrefix(s, "#EXT-X-MAP:") ||
			strings.HasPrefix(s, "#EXT-X-BYTERANGE:"):
			tags = append(tags, s)
		case !strings.HasPrefix(s, "#"):
			abs := resolveURL(base, s)
			if abs == "" {
				abs = s
			}
			tags = append(tags, abs)
			parsed = append(parsed, bkWindowSeg{uri: abs, dur: dur, pdt: pdt, lines: append([]string(nil), tags...)})
			tags = nil
			dur = 5.0
			pdt = ""
		}
	}
	for i := range parsed {
		if hasSeq {
			parsed[i].seq = seq + int64(i)
		} else {
			parsed[i].seq = int64(i)
		}
	}
	return seq, hasSeq, parsed
}

// mergeBKWindow ports ysp-live's _bk_merge_live_window. The returned playlist
// grows to at least 12 segments as new upstream segments arrive and keeps
// already-published segment lines stable.
func (st *chanState) mergeBKWindow(raw, base string) string {
	seqVal, hasSeq, parsed := parseBKPlaylist(raw, base)
	if len(parsed) == 0 {
		return raw
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(parsed) == 1 && !hasSeq && len(st.bkw) == 0 {
		return raw
	}
	if len(st.bkw) == 0 {
		st.bkw = parsed
		return raw
	}
	lastSeq := st.bkw[len(st.bkw)-1].seq
	firstSeq := st.bkw[0].seq
	if hasSeq && (seqVal+int64(len(parsed)) <= firstSeq || seqVal-lastSeq > 30) {
		st.bkw = parsed
		return raw
	}
	existingURIs := map[string]bool{}
	existingPDTs := map[string]bool{}
	for _, it := range st.bkw {
		existingURIs[it.uri] = true
		if it.pdt != "" {
			existingPDTs[it.pdt] = true
		}
	}
	updated := map[string]bkWindowSeg{}
	for _, it := range parsed {
		updated[it.uri] = it
	}
	for i, it := range st.bkw {
		if u, ok := updated[it.uri]; ok {
			st.bkw[i].dur, st.bkw[i].pdt, st.bkw[i].lines = u.dur, u.pdt, u.lines
		}
	}
	added := false
	for i, it := range parsed {
		var sNum int64
		if hasSeq {
			sNum = seqVal + int64(i)
		} else {
			sNum = st.bkw[len(st.bkw)-1].seq + 1
		}
		if existingURIs[it.uri] {
			continue
		}
		if it.pdt != "" && existingPDTs[it.pdt] {
			continue
		}
		if hasSeq && sNum <= lastSeq {
			continue
		}
		it.seq = sNum
		st.bkw = append(st.bkw, it)
		existingURIs[it.uri] = true
		if it.pdt != "" {
			existingPDTs[it.pdt] = true
		}
		added = true
	}
	maxWin := 12
	if len(parsed) > maxWin {
		maxWin = len(parsed)
	}
	if len(st.bkw) > maxWin {
		st.bkw = st.bkw[len(st.bkw)-maxWin:]
	}
	if !added && len(st.bkw) == len(parsed) && st.bkw[0].seq == seqVal {
		return raw
	}
	maxDur := 0.0
	for _, it := range st.bkw {
		if it.dur > maxDur {
			maxDur = it.dur
		}
	}
	target := int(maxDur + 0.5)
	if target < 6 {
		target = 6
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", target)
	fmt.Fprintf(&b, "#EXT-X-MEDIA-SEQUENCE:%d\n", st.bkw[0].seq)
	for _, it := range st.bkw {
		for _, line := range it.lines {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
