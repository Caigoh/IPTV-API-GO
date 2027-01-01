package cctv

import (
	"fmt"
	"strings"
	"testing"
)

func bkPL(seq int64, n int, baseSeq int64) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:5\n")
	fmt.Fprintf(&b, "#EXT-X-MEDIA-SEQUENCE:%d\n", seq)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "#EXTINF:4.0,\nhttp://bk/%d.ts\n", baseSeq+int64(i))
	}
	return b.String()
}

func TestBKMergeWindowGrowsAndKeepsSequence(t *testing.T) {
	st := &chanState{}
	raw1 := bkPL(100, 5, 0)
	out1 := st.mergeBKWindow(raw1, "http://bk/")
	if out1 != raw1 {
		t.Fatalf("first window should be returned unchanged")
	}
	if len(st.bkw) != 5 || st.bkw[0].seq != 100 {
		t.Fatalf("window not initialized: %+v", st.bkw)
	}

	raw2 := bkPL(104, 5, 4) // one overlapping segment (#4), four new (#5..#8)
	out2 := st.mergeBKWindow(raw2, "http://bk/")
	if len(st.bkw) != 9 || st.bkw[0].seq != 100 || st.bkw[len(st.bkw)-1].seq != 108 {
		t.Fatalf("window merge wrong: len=%d first=%d last=%d", len(st.bkw), st.bkw[0].seq, st.bkw[len(st.bkw)-1].seq)
	}
	if !strings.Contains(out2, "#EXT-X-MEDIA-SEQUENCE:100\n") {
		t.Fatalf("merged media sequence moved:\n%s", out2)
	}
	if !strings.Contains(out2, "http://bk/8.ts") || !strings.Contains(out2, "http://bk/0.ts") {
		t.Fatalf("merged window missing old/new segments:\n%s", out2)
	}

	// Advance beyond 12 segments: window slides but stays contiguous.
	raw3 := bkPL(109, 5, 9)
	out3 := st.mergeBKWindow(raw3, "http://bk/")
	if len(st.bkw) != 12 {
		t.Fatalf("window len=%d, want 12", len(st.bkw))
	}
	first := st.bkw[0].seq
	for i := 1; i < len(st.bkw); i++ {
		if st.bkw[i].seq != first+int64(i) {
			t.Fatalf("window sequence gap at %d: %d -> %d", i, st.bkw[i-1].seq, st.bkw[i].seq)
		}
	}
	if !strings.Contains(out3, fmt.Sprintf("#EXT-X-MEDIA-SEQUENCE:%d\n", first)) {
		t.Fatalf("merged playlist header wrong:\n%s", out3)
	}
}

func TestBKMergeResetsOnLargeJump(t *testing.T) {
	st := &chanState{}
	_ = st.mergeBKWindow(bkPL(100, 5, 0), "http://bk/")
	out := st.mergeBKWindow(bkPL(200, 5, 100), "http://bk/")
	if len(st.bkw) != 5 || st.bkw[0].seq != 200 {
		t.Fatalf("large jump should reset window: %+v", st.bkw)
	}
	if !strings.Contains(out, "#EXT-X-MEDIA-SEQUENCE:200\n") {
		t.Fatalf("raw playlist expected after jump reset:\n%s", out)
	}
}
