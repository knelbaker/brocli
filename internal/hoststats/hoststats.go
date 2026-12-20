// Package hoststats reads host CPU, memory and NVIDIA GPU usage on Linux.
package hoststats

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// CPU is a cumulative /proc/stat reading; compare two with Usage.
type CPU struct{ total, idle uint64 }

// ReadCPU returns the zero CPU if /proc/stat is unavailable.
func ReadCPU() CPU {
	data, _ := os.ReadFile("/proc/stat")
	var user, nice, system, idle, wait, irq, soft, steal uint64
	if _, err := fmt.Sscanf(string(data), "cpu %d %d %d %d %d %d %d %d",
		&user, &nice, &system, &idle, &wait, &irq, &soft, &steal); err != nil {
		return CPU{}
	}
	return CPU{user + nice + system + idle + wait + irq + soft + steal, idle + wait}
}

// Usage is the busy percentage since prev, or "n/a".
func (s CPU) Usage(prev CPU) string {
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

// Resources returns formatted memory use and per-GPU usage.
func Resources(ctx context.Context) (ram, gpu string) {
	mem, _ := os.ReadFile("/proc/meminfo")
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	gpus, _ := exec.CommandContext(probe, "nvidia-smi", "--query-gpu=index,utilization.gpu,memory.used,memory.total", "--format=csv,noheader,nounits").Output()
	cancel()
	return memoryUsage(string(mem)), gpuUsage(string(gpus))
}
