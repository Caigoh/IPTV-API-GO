package cctv

import (
	"context"
	"os"
	"testing"
)

func TestLiveFetchPlayInfo(t *testing.T) {
	if os.Getenv("CCTV_LIVE") == "" {
		t.Skip("set CCTV_LIVE=1 to test live bkliveinfo")
	}
	ch := FindChannel("cctv1")
	info, err := FetchPlayInfo(context.Background(), ch, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("urls=%v headers=%v", info.URLs, info.Headers)
}
