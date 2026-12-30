package probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHLSSpeedAndResolution(t *testing.T) {
	seg := make([]byte, 64*1024)
	mux := http.NewServeMux()
	var base string
	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:RESOLUTION=1280x720\nv720.m3u8\n#EXT-X-STREAM-INF:RESOLUTION=1920x1080\nv1080.m3u8\n"))
	})
	mux.HandleFunc("/v720.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXTINF:2,\nseg.ts\n#EXTINF:2,\nseg.ts?2\n#EXT-X-ENDLIST\n"))
	})
	mux.HandleFunc("/v1080.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXTINF:2,\nseg.ts\n#EXTINF:2,\nseg.ts?2\n#EXT-X-ENDLIST\n"))
	})
	mux.HandleFunc("/seg.ts", func(w http.ResponseWriter, r *http.Request) { w.Write(seg) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	base = srv.URL
	opt := Options{FilterAd: true, Timeout: 3 * time.Second, Client: srv.Client(), UserAgent: "test"}
	res := Test(context.Background(), base+"/master.m3u8", nil, opt)
	if !res.OK {
		t.Fatalf("expected ok, got %+v", res)
	}
	if res.Width != 1920 || res.Height != 1080 || res.Resolution != "1920x1080" {
		t.Fatalf("resolution wrong: %+v", res)
	}
	if res.Speed <= 0 {
		t.Fatalf("speed not measured: %+v", res)
	}
}

func TestAdFilterAndDirect(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ad.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXTINF:2,\nhttp://example/ad/seg.ts\n#EXT-X-ENDLIST\n"))
	})
	mux.HandleFunc("/direct.ts", func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 32*1024)) })
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	opt := Options{FilterAd: true, Timeout: 2 * time.Second, Client: srv.Client()}
	if res := Test(context.Background(), srv.URL+"/ad.m3u8", nil, opt); res.OK {
		t.Fatalf("ad playlist should fail: %+v", res)
	}
	if res := Test(context.Background(), srv.URL+"/direct.ts", nil, opt); !res.OK {
		t.Fatalf("direct stream should pass: %+v", res)
	}
	if res := Test(context.Background(), srv.URL+"/empty", nil, opt); res.OK {
		t.Fatalf("404 should fail: %+v", res)
	}
}
