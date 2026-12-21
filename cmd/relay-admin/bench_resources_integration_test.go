//go:build integration

package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// These counters describe the Linux kernel visible to the fixture, including
// other processes in the VM. Faults and swap pages are cumulative since boot.
type benchHostResources struct {
	MemAvailableKiB uint64 `json:"mem_available_kib"`
	MemTotalKiB     uint64 `json:"mem_total_kib"`
	MajorFaults     uint64 `json:"pgmajfault"`
	SwapInPages     uint64 `json:"pswpin"`
	SwapOutPages    uint64 `json:"pswpout"`
}

func sampleBenchHostResources() *benchHostResources {
	mem, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil
	}
	vm, err := os.ReadFile("/proc/vmstat")
	if err != nil {
		return nil
	}
	return parseBenchHostResources(string(mem), string(vm))
}

func parseBenchHostResources(mem, vm string) *benchHostResources {
	var result benchHostResources
	for _, field := range []struct {
		source string
		name   string
		unit   string
		dest   *uint64
	}{
		{mem, "MemAvailable:", "kB", &result.MemAvailableKiB},
		{mem, "MemTotal:", "kB", &result.MemTotalKiB},
		{vm, "pgmajfault", "", &result.MajorFaults},
		{vm, "pswpin", "", &result.SwapInPages},
		{vm, "pswpout", "", &result.SwapOutPages},
	} {
		var value string
		for line := range strings.Lines(field.source) {
			if !strings.HasPrefix(line, field.name) {
				continue
			}
			parts := strings.Fields(line)
			if len(parts) < 2 || parts[0] != field.name {
				continue
			}
			if strings.Join(parts[2:], " ") != field.unit {
				return nil
			}
			value = parts[1]
			break
		}
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return nil
		}
		*field.dest = n
	}
	return &result
}

func TestBenchHostResources(t *testing.T) {
	const mem = "MemTotal:  6024000 kB\nMemFree: 41 kB\nMemAvailable:\t1024 kB\n"
	const vm = "pswpin 0\npgmajfault 4294967296\npswpout 17"
	want := benchHostResources{MemTotalKiB: 6024000, MemAvailableKiB: 1024, MajorFaults: 4294967296, SwapOutPages: 17}
	if got := parseBenchHostResources(mem, vm); got == nil || *got != want {
		t.Fatalf("unexpected resources: %+v", got)
	}
	if parseBenchHostResources(strings.ReplaceAll(mem, "kB", "MB"), vm) != nil ||
		parseBenchHostResources(mem, strings.ReplaceAll(vm, "pswpin", "pswpin_extra")) != nil ||
		parseBenchHostResources(mem, strings.ReplaceAll(vm, "17", "-1")) != nil {
		t.Fatal("invalid or incomplete resource counters accepted")
	}
}
