package app

import (
	"bufio"
	"context"
	"os"
	"strconv"
	"strings"
	"time"
)

func (a *App) sampleLoop(ctx context.Context) {
	a.sampleResources()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.sampleResources()
		}
	}
}

func readUintFile(path string) (uint64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	s := strings.TrimSpace(string(data))
	if s == "max" {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil
}

func cgroupCPUUsageUsec() (uint64, bool) {
	f, err := os.Open("/sys/fs/cgroup/cpu.stat")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && fields[0] == "usage_usec" {
			n, err := strconv.ParseUint(fields[1], 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

func processCPUUsec() (uint64, bool) {
	data, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0, false
	}
	// comm may contain spaces; split after the last ')'.
	idx := strings.LastIndex(string(data), ")")
	if idx < 0 {
		return 0, false
	}
	fields := strings.Fields(string(data)[idx+1:])
	if len(fields) < 15 {
		return 0, false
	}
	ut, _ := strconv.ParseUint(fields[11], 10, 64)
	st, _ := strconv.ParseUint(fields[12], 10, 64)
	// Linux USER_HZ is 100 on all supported targets.
	return (ut + st) * 10000, true
}

func processRSSBytes() int64 {
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return 0
	}
	pages, _ := strconv.ParseInt(fields[1], 10, 64)
	return pages * int64(os.Getpagesize())
}

func (a *App) sampleResources() {
	var mem int64
	if v, ok := readUintFile("/sys/fs/cgroup/memory.current"); ok {
		mem = int64(v)
	} else {
		mem = processRSSBytes()
	}
	var limit int64
	if v, ok := readUintFile("/sys/fs/cgroup/memory.max"); ok && v > 0 && v < 1<<50 {
		limit = int64(v)
	}
	cpu, ok := cgroupCPUUsageUsec()
	if !ok {
		cpu, ok = processCPUUsec()
	}
	now := time.Now()
	a.mu.Lock()
	if ok && a.lastCPU > 0 && now.After(a.lastCPUT) {
		dU := float64(cpu - a.lastCPU)
		dT := float64(now.Sub(a.lastCPUT).Microseconds())
		if dT > 0 && cpu >= a.lastCPU {
			a.cpuPct = dU / dT * 100
		}
	}
	if ok {
		a.lastCPU, a.lastCPUT = cpu, now
	}
	a.memBytes, a.memLimit, a.hasRes = mem, limit, true
	a.mu.Unlock()
}
