package cctv

import (
	"fmt"
	"strings"
	"testing"
)

func makePlaylist(seq int64, n int, urls func(int64) string, extra ...string) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:5\n")
	fmt.Fprintf(&b, "#EXT-X-MEDIA-SEQUENCE:%d\n", seq)
	for _, e := range extra {
		b.WriteString(e + "\n")
	}
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "#EXTINF:4.0,\n%s\n", urls(seq+int64(i)))
	}
	return b.String()
}

func TestTimelineMonotonicAcrossSourceSwitch(t *testing.T) {
	var tl playlistTimeline
	bk := makePlaylist(1000, 5, func(seq int64) string { return fmt.Sprintf("http://bk/%d.ts", seq) })
	out1, base1 := tl.publish("bk", bk, "http://bk/", 1, "")
	if base1 != "http://bk/" {
		t.Fatalf("base = %q", base1)
	}
	if !strings.Contains(out1, "#EXT-X-MEDIA-SEQUENCE:1000\n") {
		t.Fatalf("first media sequence not preserved:\n%s", out1)
	}
	if strings.Contains(out1, "#EXT-X-DISCONTINUITY\n") {
		t.Fatalf("unexpected discontinuity on first playlist:\n%s", out1)
	}

	// Upgrade to device stream: upstream sequence restarts far backwards.
	dev := makePlaylist(40, 6, func(seq int64) string { return fmt.Sprintf("http://dev/%d.ts", seq) })
	out2, base2 := tl.publish("device", dev, "http://dev/", 2, "")
	if base2 != "http://dev/" {
		t.Fatalf("base = %q", base2)
	}
	if !strings.Contains(out2, "#EXT-X-MEDIA-SEQUENCE:1005\n") {
		t.Fatalf("media sequence did not continue after switch:\n%s", out2)
	}
	if strings.Count(out2, "#EXT-X-DISCONTINUITY\n") != 1 {
		t.Fatalf("expected one discontinuity marker after switch:\n%s", out2)
	}
	// The discontinuity must precede the first segment.
	di := strings.Index(out2, "#EXT-X-DISCONTINUITY\n")
	ei := strings.Index(out2, "#EXTINF:")
	if di < 0 || ei < 0 || di > ei {
		t.Fatalf("discontinuity marker is not before first segment:\n%s", out2)
	}

	// Next device polling cycle advances by one segment.
	dev2 := makePlaylist(41, 6, func(seq int64) string { return fmt.Sprintf("http://dev/%d.ts", seq) })
	out3, _ := tl.publish("device", dev2, "http://dev/", 3, "")
	if !strings.Contains(out3, "#EXT-X-MEDIA-SEQUENCE:1006\n") {
		t.Fatalf("media sequence did not advance normally:\n%s", out3)
	}
	if strings.Contains(out3, "#EXT-X-DISCONTINUITY\n") {
		t.Fatalf("unexpected new discontinuity marker in steady state:\n%s", out3)
	}
	if !strings.Contains(out3, "#EXT-X-DISCONTINUITY-SEQUENCE:1\n") {
		t.Fatalf("discontinuity sequence should stay cumulative:\n%s", out3)
	}
	if tl.discontinuityOffset < 0 {
		t.Fatalf("bad discontinuity offset: %d", tl.discontinuityOffset)
	}
}

func TestTimelineOlderRequestGetsLatest(t *testing.T) {
	var tl playlistTimeline
	bk := makePlaylist(500, 4, func(seq int64) string { return fmt.Sprintf("http://bk/%d.ts", seq) })
	_, _ = tl.publish("bk", bk, "http://bk/", 10, "")
	dev := makePlaylist(70, 5, func(seq int64) string { return fmt.Sprintf("http://dev/%d.ts", seq) })
	latest, latestBase := tl.publish("device", dev, "http://dev/", 11, "")
	stale, staleBase := tl.publish("bk", bk, "http://bk/", 10, "")
	if stale != latest || staleBase != latestBase {
		t.Fatalf("older request should receive latest normalized playlist, got base %q", staleBase)
	}
}

func TestTimelineStripsVodTagsAndKeepsPdt(t *testing.T) {
	var tl playlistTimeline
	raw := strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-VERSION:3",
		"#EXT-X-PLAYLIST-TYPE:VOD",
		"#EXT-X-MEDIA-SEQUENCE:7",
		"#EXT-X-DISCONTINUITY-SEQUENCE:2",
		"#EXT-X-PROGRAM-DATE-TIME:2027-01-02T04:00:00+08:00",
		"#EXTINF:4.0,",
		"http://x/7.ts",
		"#EXT-X-ENDLIST",
	}, "\n")
	out, _ := tl.publish("bk", raw, "http://x/", 1, "")
	if strings.Contains(out, "#EXT-X-PLAYLIST-TYPE:") || strings.Contains(out, "#EXT-X-ENDLIST") {
		t.Fatalf("VOD/endlist tags not stripped:\n%s", out)
	}
	if !strings.Contains(out, "#EXT-X-PROGRAM-DATE-TIME:") {
		t.Fatalf("PDT should remain:\n%s", out)
	}
	if !strings.Contains(out, "#EXT-X-DISCONTINUITY-SEQUENCE:2\n") {
		t.Fatalf("discontinuity sequence should remain:\n%s", out)
	}
}

func TestTimelinePreserveKeyIVs(t *testing.T) {
	var tl playlistTimeline
	raw := strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-VERSION:3",
		"#EXT-X-MEDIA-SEQUENCE:10",
		"#EXT-X-KEY:METHOD=AES-128,URI=\"http://k\"",
		"#EXTINF:4.0,",
		"http://x/10.ts",
		"#EXTINF:4.0,",
		"http://x/11.ts",
	}, "\n")
	out, _ := tl.publish("bk", raw, "http://x/", 1, "")
	// First publishing has offset 0, so IVs are untouched.
	if strings.Contains(out, "IV=0x") {
		t.Fatalf("first publish should not rewrite key IV:\n%s", out)
	}
	// Force a sequence reset -> IV must become explicit per segment.
	raw2 := strings.ReplaceAll(raw, "MEDIA-SEQUENCE:10", "MEDIA-SEQUENCE:2")
	out2, _ := tl.publish("bk", raw2, "http://x/", 2, "")
	if !strings.Contains(out2, `,IV=0x00000000000000000000000000000002`) ||
		!strings.Contains(out2, `,IV=0x00000000000000000000000000000003`) {
		t.Fatalf("shifted encrypted playlist should have explicit IVs:\n%s", out2)
	}
}
