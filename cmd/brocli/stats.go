package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type sessionStats struct {
	active, browsers atomic.Int64
	mu               sync.Mutex
	windows          []trackedWindow
}

type cpuSample struct{ total, idle uint64 }

func readCPU() cpuSample {
	data, _ := os.ReadFile("/proc/stat")
	var user, nice, system, idle, wait, irq, soft, steal uint64
	if _, err := fmt.Sscanf(string(data), "cpu %d %d %d %d %d %d %d %d",
		&user, &nice, &system, &idle, &wait, &irq, &soft, &steal); err != nil {
		return cpuSample{}
	}
	return cpuSample{user + nice + system + idle + wait + irq + soft + steal, idle + wait}
}

func (s cpuSample) usage(prev cpuSample) string {
	if prev.total == 0 || s.total <= prev.total || s.idle < prev.idle || s.idle-prev.idle > s.total-prev.total {
		return "n/a"
	}
	return fmt.Sprintf("%.0f%%", 100*(1-float64(s.idle-prev.idle)/float64(s.total-prev.total)))
}

func memoryUsage(data string) string {
	var total, available int64
	available = -1
	for _, line := range strings.Split(data, "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fmt.Sscanf(line, "MemTotal: %d", &total)
		} else if strings.HasPrefix(line, "MemAvailable:") {
			fmt.Sscanf(line, "MemAvailable: %d", &available)
		}
	}
	if total <= 0 || available < 0 || available > total {
		return "n/a"
	}
	return fmt.Sprintf("%.1f/%.1f GiB", float64(total-available)/(1<<20), float64(total)/(1<<20))
}

func gpuUsage(data string) string {
	var devices []string
	for _, line := range strings.Split(data, "\n") {
		var id, busy, used, total int
		if _, err := fmt.Sscanf(line, "%d, %d, %d, %d", &id, &busy, &used, &total); err == nil {
			devices = append(devices, fmt.Sprintf("GPU%d %d%% VRAM %d/%d MiB", id, busy, used, total))
		}
	}
	if len(devices) == 0 {
		return "GPU n/a"
	}
	return strings.Join(devices, " | ")
}

func (s *sessionStats) monitor(ctx context.Context, total int) {
	var previous map[int]processSample
	round := 0
	prev := readCPU()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			now := readCPU()
			ram, gpu := hostResources(ctx)
			if ctx.Err() != nil {
				return
			}
			fmt.Printf("[stats] sessions %d/%d | browsers %d | host CPU %s RAM %s | %s\n", s.active.Load(), total, s.browsers.Load(), now.usage(prev), ram, gpu)
			prev = now
			previous = s.reportBrowsers(previous, round)
			round++
		}
	}
}

func hostResources(ctx context.Context) (string, string) {
	mem, _ := os.ReadFile("/proc/meminfo")
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	gpus, _ := exec.CommandContext(probe, "nvidia-smi", "--query-gpu=index,utilization.gpu,memory.used,memory.total", "--format=csv,noheader,nounits").Output()
	cancel()
	return memoryUsage(string(mem)), gpuUsage(string(gpus))
}
