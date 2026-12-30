// Package cron implements a small, dependency-free 5-field cron parser.
// Fields: minute hour day-of-month month day-of-week. Supports *, lists,
// ranges and steps (e.g. */30, 6-18/2). Sunday is 0 or 7.
package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Spec struct {
	minute, hour, dom, month, dow [64]bool
	domAny, dowAny                bool
	raw                           string
}

// Parse parses a standard five-field cron expression.
func Parse(expr string) (*Spec, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron 需要 5 个字段，当前为 %d 个", len(fields))
	}
	s := &Spec{raw: strings.Join(fields, " ")}
	parsers := []struct {
		field           string
		min, max, shift int
		dst             *[64]bool
	}{
		{fields[0], 0, 59, 0, &s.minute},
		{fields[1], 0, 23, 0, &s.hour},
		{fields[2], 1, 31, 0, &s.dom},
		{fields[3], 1, 12, 0, &s.month},
		{fields[4], 0, 7, 0, &s.dow},
	}
	for i, p := range parsers {
		if err := parseField(p.field, p.min, p.max, p.dst); err != nil {
			return nil, fmt.Errorf("cron 第 %d 项 %q 无效: %w", i+1, p.field, err)
		}
	}
	s.domAny = fields[2] == "*"
	s.dowAny = fields[4] == "*"
	if s.dow[7] {
		s.dow[0] = true
	}
	return s, nil
}

// Valid reports whether expr is a valid cron expression.
func Valid(expr string) bool {
	_, err := Parse(expr)
	return err == nil
}

func parseField(field string, min, max int, dst *[64]bool) error {
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("空片段")
		}
		step := 1
		if idx := strings.Index(part, "/"); idx >= 0 {
			n, err := strconv.Atoi(part[idx+1:])
			if err != nil || n <= 0 {
				return fmt.Errorf("步长无效")
			}
			step = n
			part = part[:idx]
		}
		lo, hi := min, max
		if part != "*" {
			if idx := strings.Index(part, "-"); idx >= 0 {
				a, err1 := strconv.Atoi(part[:idx])
				b, err2 := strconv.Atoi(part[idx+1:])
				if err1 != nil || err2 != nil || a > b {
					return fmt.Errorf("范围无效")
				}
				lo, hi = a, b
			} else {
				n, err := strconv.Atoi(part)
				if err != nil {
					return fmt.Errorf("不是数字")
				}
				lo, hi = n, n
				if step > 1 {
					hi = max
				}
			}
		}
		if lo < min || hi > max {
			return fmt.Errorf("超出范围 %d-%d", min, max)
		}
		for v := lo; v <= hi; v += step {
			dst[v] = true
		}
	}
	return nil
}

// Next returns the first matching minute strictly after t, up to five years ahead.
func (s *Spec) Next(t time.Time) time.Time {
	cand := t.Truncate(time.Minute).Add(time.Minute)
	limit := cand.AddDate(5, 0, 0)
	for cand.Before(limit) {
		if !s.month[int(cand.Month())] {
			cand = time.Date(cand.Year(), cand.Month()+1, 1, 0, 0, 0, 0, cand.Location())
			continue
		}
		if !s.dayMatches(cand) {
			cand = time.Date(cand.Year(), cand.Month(), cand.Day()+1, 0, 0, 0, 0, cand.Location())
			continue
		}
		if !s.hour[cand.Hour()] {
			cand = cand.Truncate(time.Hour).Add(time.Hour)
			continue
		}
		if !s.minute[cand.Minute()] {
			cand = cand.Add(time.Minute)
			continue
		}
		return cand
	}
	return time.Time{}
}

func (s *Spec) dayMatches(t time.Time) bool {
	domOK := s.dom[t.Day()]
	dowOK := s.dow[int(t.Weekday())]
	if s.domAny && s.dowAny {
		return true
	}
	if s.domAny {
		return dowOK
	}
	if s.dowAny {
		return domOK
	}
	return domOK || dowOK
}

// String returns the normalized expression.
func (s *Spec) String() string { return s.raw }
