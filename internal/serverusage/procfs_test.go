// SPDX-License-Identifier: Apache-2.0

package serverusage

import "testing"

func TestParseCPUStatUsesAggregateCounters(t *testing.T) {
	content := "cpu  100 0 100 800 100 0 0 0 50 0\ncpu0 50 0 50 400 50 0 0 0 25 0\n"
	got, err := parseCPUStat(content)
	if err != nil {
		t.Fatalf("parseCPUStat: %v", err)
	}
	if got.total != 1100 || got.busy != 200 {
		t.Fatalf("parsed cpu counters = %+v, want total 1100 busy 200", got)
	}
}

func TestParseCPUStatRejectsBrokenInput(t *testing.T) {
	for _, content := range []string{
		"",
		"cpu0 100 100 100 800\n",
		"cpu 100 100\n",
		"cpu 0 0 0 0\n",
		"cpu x 0 0 100\n",
	} {
		if _, err := parseCPUStat(content); err == nil {
			t.Fatalf("parseCPUStat(%q) succeeded", content)
		}
	}
}

func TestCPUUsagePctUsesTheDelta(t *testing.T) {
	previous := cpuTimes{busy: 200, total: 1100}
	current := cpuTimes{busy: 250, total: 1200}
	if got := cpuUsagePct(previous, current); got != 50 {
		t.Fatalf("cpuUsagePct = %v, want 50", got)
	}
	if got := cpuUsagePct(current, current); got != 0 {
		t.Fatalf("unchanged counters = %v, want 0", got)
	}
	if got := cpuUsagePct(previous, cpuTimes{busy: 200, total: 2000}); got != 0 {
		t.Fatalf("idle interval = %v, want 0", got)
	}
	if got := cpuUsagePct(cpuTimes{busy: 10, total: 100}, cpuTimes{busy: 200, total: 200}); got != 100 {
		t.Fatalf("busy interval = %v, want 100", got)
	}
}

func TestParseMemInfoPrefersMemAvailable(t *testing.T) {
	content := "MemTotal:       16384 kB\nMemFree:         1000 kB\nMemAvailable:    8192 kB\nBuffers:          100 kB\nCached:          1000 kB\n"
	got, err := parseMemInfo(content)
	if err != nil {
		t.Fatalf("parseMemInfo: %v", err)
	}
	if got.totalBytes != 16384*1024 || got.usedBytes != 8192*1024 {
		t.Fatalf("memory bytes = %+v", got)
	}
	if got.usagePct != 50 {
		t.Fatalf("memory usage = %v, want 50", got.usagePct)
	}
}

func TestParseMemInfoFallsBackToFreeBuffersCached(t *testing.T) {
	content := "MemTotal:       1000 kB\nMemFree:         200 kB\nBuffers:         100 kB\nCached:          300 kB\n"
	got, err := parseMemInfo(content)
	if err != nil {
		t.Fatalf("parseMemInfo: %v", err)
	}
	if got.usedBytes != 400*1024 || got.usagePct != 40 {
		t.Fatalf("fallback memory = %+v", got)
	}
}

func TestParseMemInfoRejectsMissingTotal(t *testing.T) {
	if _, err := parseMemInfo("MemFree: 100 kB\n"); err == nil {
		t.Fatal("parseMemInfo without MemTotal succeeded")
	}
}

func TestParseLoadAvg(t *testing.T) {
	got, err := parseLoadAvg("0.42 1.25 2.5 1/234 5678\n")
	if err != nil {
		t.Fatalf("parseLoadAvg: %v", err)
	}
	if got != [3]float64{0.42, 1.25, 2.5} {
		t.Fatalf("loads = %v", got)
	}
	for _, content := range []string{"", "0.1 0.2", "-1 0.2 0.3", "NaN 0 0"} {
		if _, err := parseLoadAvg(content); err == nil {
			t.Fatalf("parseLoadAvg(%q) succeeded", content)
		}
	}
}

func TestUsageFromBytesClampsAndValidates(t *testing.T) {
	got, err := usageFromBytes(50, 100)
	if err != nil || got.usedBytes != 50 || got.totalBytes != 100 || got.usagePct != 50 {
		t.Fatalf("usageFromBytes(50, 100) = %+v, %v", got, err)
	}
	got, err = usageFromBytes(150, 100)
	if err != nil || got.usedBytes != 100 || got.usagePct != 100 {
		t.Fatalf("usageFromBytes(150, 100) = %+v, %v", got, err)
	}
	if _, err := usageFromBytes(1, 0); err == nil {
		t.Fatal("usageFromBytes with zero total succeeded")
	}
}
