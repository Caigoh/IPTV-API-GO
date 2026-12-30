package cron

import (
	"testing"
	"time"
)

func TestParseAndNext(t *testing.T) {
	s, err := Parse("0 6,18 * * *")
	if err != nil {
		t.Fatal(err)
	}
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 31, 7, 30, 0, 0, loc)
	got := s.Next(now)
	want := time.Date(2026, 12, 31, 18, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("Next=%v want %v", got, want)
	}
	for _, bad := range []string{"", "0 6 * *", "61 * * * *", "*/0 * * * *", "a b c d e"} {
		if Valid(bad) {
			t.Fatalf("expected invalid: %q", bad)
		}
	}
}

func TestStepAndWeekday(t *testing.T) {
	s, err := Parse("*/15 8-10 * * 1-5")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-12-31 is Thursday, 10:16 -> next 10:30
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 31, 10, 16, 0, 0, loc)
	got := s.Next(now)
	want := time.Date(2026, 12, 31, 10, 30, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("Next=%v want %v", got, want)
	}
}
