package cctv

import (
	"testing"
	"time"
)

func TestZapDebounceConfigAnd4K(t *testing.T) {
	t.Setenv("CCTV_ZAP_DEBOUNCE", "")
	if got := zapDebounceFromEnv(); got != 10*time.Second {
		t.Fatalf("default zap debounce = %v, want 10s", got)
	}
	t.Setenv("CCTV_ZAP_DEBOUNCE", "0")
	if got := zapDebounceFromEnv(); got != 0 {
		t.Fatalf("disabled zap debounce = %v, want 0", got)
	}
	for _, slug := range []string{"cctv4k", "cctv8k", "cctv164k"} {
		if !isTrue4KChannel(slug) {
			t.Fatalf("%s must be true 4K channel", slug)
		}
	}
	if isTrue4KChannel("cctv3") {
		t.Fatal("cctv3 must not be true 4K channel")
	}
}

func TestZapDebouncedSchedulesAndFreshEntryBypasses(t *testing.T) {
	t.Setenv("CCTV_HIGH_BITRATE", "1")
	t.Setenv("CCTV_ZAP_DEBOUNCE", "10")
	g := NewGateway(0, "", "", 0)
	g.zapDebounce = time.Hour
	g.dev.disabled = false
	st := g.states["cctv3"]

	if !g.zapDebouncedRequest(st) {
		t.Fatal("first tune-in to non-4K backend channel must be debounced to 1080p")
	}
	if !g.zapPendingChannels["cctv3"] {
		t.Fatal("zap pending flag not set")
	}
	if g.highBitrateUpgradeAllowed("cctv3") {
		t.Fatal("high bitrate upgrade must be blocked while zap pending")
	}
	if !g.zapDebouncedRequest(st) {
		t.Fatal("repeated request while pending must stay on 1080p")
	}
	g.cancelZapPending("cctv3")
	if g.zapPendingChannels["cctv3"] || !g.highBitrateUpgradeAllowed("cctv3") {
		t.Fatal("cancelZapPending must clear pending and allow immediate high-bitrate fallback")
	}
	// Simulate a new tune-in window for the fresh-entry bypass check below.
	g.zapTimes["cctv3"] = time.Now().Add(-2 * time.Hour)

	// A freshly resolved device entry lets the next tune-in go straight to
	// high bitrate, matching ysp-live's fresh-cache bypass.
	g.dev.mu.Lock()
	g.dev.entries["cctv3"] = &deviceEntry{slug: "cctv3", expiresAt: time.Now().Add(60 * time.Second)}
	g.dev.mu.Unlock()
	delete(g.zapPendingChannels, "cctv3")
	if g.zapDebouncedRequest(st) {
		t.Fatal("fresh device entry must bypass zap debounce")
	}
	if !g.highBitrateUpgradeAllowed("cctv3") {
		t.Fatal("high bitrate should be allowed with fresh entry")
	}

	// True 4K channels never wait for debounce.
	if g.zapDebouncedRequest(g.states["cctv4k"]) {
		t.Fatal("4K channel must not be debounced")
	}
}
