package main

import "testing"

func TestHostStats(t *testing.T) {
	if got := (cpuSample{200, 125}).usage(cpuSample{100, 50}); got != "25%" {
		t.Fatal(got)
	}
	if got := memoryUsage("MemTotal: 2097152 kB\nMemFree: 0 kB\nMemAvailable: 524288 kB"); got != "1.5/2.0 GiB" {
		t.Fatal(got)
	}
	if got := gpuUsage("0, 18, 900, 16000\n1, 21, 1234, 16000\n"); got != "GPU0 18% VRAM 900/16000 MiB | GPU1 21% VRAM 1234/16000 MiB" {
		t.Fatal(got)
	}
	if (cpuSample{}).usage(cpuSample{}) != "n/a" || memoryUsage("") != "n/a" || gpuUsage("") != "GPU n/a" {
		t.Fatal("missing metrics should be unavailable")
	}
}
