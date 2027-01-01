package cctv

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// playlistTimeline mirrors ysp-live's LiveTimeline.publish(): it keeps the
// HLS media sequence monotonic across source switches (1080p bkliveinfo ->
// device high bitrate) and upstream sequence resets, and inserts an
// EXT-X-DISCONTINUITY boundary where the timeline breaks. Without this an
// HLS player sees MEDIA-SEQUENCE jump backwards every time the gateway
// upgrades a channel or refreshes its device session, which makes the decoder
// flush and drop frames.
type playlistTimeline struct {
	source              string
	hasSource           bool
	offset              int64
	nextSequence        int64
	lastFirst           int64
	discontinuityOffset int64
	lastDiscontinuity   int64
	boundarySet         bool
	boundary            int64
	publishedRequest    uint64
	playlist            string
	base                string
	origin              string
}

func timelineSource(mode string) string {
	switch {
	case strings.HasPrefix(mode, "go-device-"):
		return "device"
	case strings.HasPrefix(mode, "go-bkliveinfo"):
		return "bk"
	case mode == "":
		return "idle"
	default:
		return mode
	}
}

var timelineKeyAttrRe = regexp.MustCompile(`(?:^|,)([A-Z0-9-]+)=("[^"]*"|[^,]*)`)

// preserveKeyIVs matches the original behavior for encrypted playlists whose
// media sequence is shifted: an implicit key IV is not valid across a shifted
// sequence, so give every segment an explicit IV derived from its original
// sequence number.
func preserveKeyIVs(lines []string, first int64) []string {
	implicitKey := ""
	addedIV := false
	result := make([]string, 0, len(lines)+1)
	for _, line := range lines {
		if strings.HasPrefix(line, "#EXT-X-KEY:") {
			attrs := map[string]string{}
			if idx := strings.Index(line, ":"); idx >= 0 {
				for _, m := range timelineKeyAttrRe.FindAllStringSubmatch(line[idx+1:], -1) {
					attrs[m[1]] = m[2]
				}
			}
			if v, ok := attrs["KEYFORMAT"]; !ok || v == `"identity"` {
				implicitKey = ""
				if method, ok := attrs["METHOD"]; ok && method != "NONE" {
					if _, hasIV := attrs["IV"]; !hasIV {
						implicitKey = line
						continue
					}
				}
			}
		}
		if strings.HasPrefix(line, "#EXTINF:") {
			if implicitKey != "" {
				result = append(result, fmt.Sprintf("%s,IV=0x%032x", implicitKey, first))
				addedIV = true
			}
			first++
		}
		result = append(result, line)
	}
	if !addedIV {
		return result
	}
	versionIdx := -1
	for i, s := range result {
		if strings.HasPrefix(s, "#EXT-X-VERSION:") {
			versionIdx = i
			break
		}
	}
	if versionIdx < 0 {
		result = append(result, "")
		copy(result[2:], result[1:])
		result[1] = "#EXT-X-VERSION:2"
	} else if result[versionIdx] == "#EXT-X-VERSION:1" {
		result[versionIdx] = "#EXT-X-VERSION:2"
	}
	return result
}

// publish normalizes one upstream playlist for a player. started is a
// monotonically increasing request id; concurrent requests that began before
// the latest publish receive the latest playlist instead of publishing an
// older snapshot.
func (t *playlistTimeline) publish(source, raw, base string, started uint64, origin string) (string, string) {
	if t.publishedRequest > 0 && started < t.publishedRequest && t.playlist != "" {
		return t.playlist, t.base
	}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	count := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "#EXTINF:") {
			count++
		}
	}
	if count == 0 {
		return raw, base
	}

	var first, discFirst int64
	hadDiscTag := false
	for _, line := range lines {
		if strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:") {
			if v, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:")), 10, 64); err == nil {
				first = v
			}
		} else if strings.HasPrefix(line, "#EXT-X-DISCONTINUITY-SEQUENCE:") {
			hadDiscTag = true
			if v, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-DISCONTINUITY-SEQUENCE:")), 10, 64); err == nil {
				discFirst = v
			}
		}
	}

	switched := t.hasSource && (source != t.source || first < t.lastFirst)
	if switched {
		t.offset = t.nextSequence - first
		t.discontinuityOffset = t.lastDiscontinuity - discFirst
		firstURI := len(lines)
		for i, line := range lines {
			if line != "" && !strings.HasPrefix(line, "#") {
				firstURI = i
				break
			}
		}
		hasBoundaryMarker := false
		for _, line := range lines[:firstURI] {
			if line == "#EXT-X-DISCONTINUITY" {
				hasBoundaryMarker = true
				break
			}
		}
		if !hasBoundaryMarker {
			t.boundarySet = true
			t.boundary = first
		} else {
			t.boundarySet = false
		}
	}

	localFirst := first + t.offset
	disc := discFirst + t.discontinuityOffset
	if t.boundarySet && first > t.boundary {
		disc++
	}
	insertMarker := t.boundarySet && t.boundary == first
	if localFirst+int64(count) > t.nextSequence {
		t.nextSequence = localFirst + int64(count)
	}
	t.lastFirst = first
	markers := int64(0)
	for _, line := range lines {
		if line == "#EXT-X-DISCONTINUITY" {
			markers++
		}
	}
	added := int64(0)
	if insertMarker {
		added = 1
	}
	if disc+markers+added > t.lastDiscontinuity {
		t.lastDiscontinuity = disc + markers + added
	}

	filtered := make([]string, 0, len(lines)+3)
	for _, line := range lines {
		if strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:") ||
			strings.HasPrefix(line, "#EXT-X-DISCONTINUITY-SEQUENCE:") ||
			strings.HasPrefix(line, "#EXT-X-PLAYLIST-TYPE:") ||
			line == "#EXT-X-ENDLIST" {
			continue
		}
		filtered = append(filtered, line)
	}
	lines = filtered
	if t.offset != 0 {
		hasKey := false
		for _, line := range lines {
			if strings.HasPrefix(line, "#EXT-X-KEY:") {
				hasKey = true
				break
			}
		}
		if hasKey {
			lines = preserveKeyIVs(lines, first)
		}
	}

	header := []string{fmt.Sprintf("#EXT-X-MEDIA-SEQUENCE:%d", localFirst)}
	if disc != 0 || hadDiscTag {
		header = append(header, fmt.Sprintf("#EXT-X-DISCONTINUITY-SEQUENCE:%d", disc))
	}
	if len(lines) == 0 {
		lines = append(lines, "#EXTM3U")
	}
	insertAt := 1
	if insertAt > len(lines) {
		insertAt = len(lines)
	}
	lines = append(lines, make([]string, len(header))...)
	copy(lines[insertAt+len(header):], lines[insertAt:])
	copy(lines[insertAt:], header)
	if insertMarker {
		segIdx := len(lines)
		for i, line := range lines {
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "#EXTINF:") ||
				strings.HasPrefix(line, "#EXT-X-PROGRAM-DATE-TIME:") ||
				strings.HasPrefix(line, "#EXT-X-BYTERANGE:") ||
				strings.HasPrefix(line, "#EXT-X-KEY:") ||
				strings.HasPrefix(line, "#EXT-X-MAP:") ||
				!strings.HasPrefix(line, "#") {
				segIdx = i
				break
			}
		}
		lines = append(lines, "")
		copy(lines[segIdx+1:], lines[segIdx:])
		lines[segIdx] = "#EXT-X-DISCONTINUITY"
	}

	t.source = source
	t.hasSource = true
	t.publishedRequest = started
	t.origin = origin
	t.base = base
	t.playlist = strings.Join(lines, "\n") + "\n"
	return t.playlist, base
}
