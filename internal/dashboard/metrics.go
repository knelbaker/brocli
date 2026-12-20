package dashboard

import (
	"context"
	"fmt"
	"os"
	"roblox-cli/internal/browser"
	"roblox-cli/internal/hoststats"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/performance"
	"github.com/chromedp/chromedp"
)

type pageSample struct {
	at         time.Time
	tasks      float64
	busy, heap string
}

func samplePage(parent context.Context, prev pageSample) pageSample {
	ctx, cancel := context.WithTimeout(parent, 1500*time.Millisecond)
	defer cancel()
	if prev.at.IsZero() {
		if _, err := chromedp.Call(ctx, performance.Enable, performance.EnableParams{}); err != nil {
			return pageSample{}
		}
	}
	result, err := chromedp.Call(ctx, performance.GetMetrics, cdp.Empty{})
	if err != nil {
		return pageSample{}
	}
	return pageMetrics(result.Metrics, prev, time.Now())
}

func pageMetrics(metrics []*performance.Metric, prev pageSample, now time.Time) pageSample {
	var s pageSample
	for _, m := range metrics {
		if m == nil {
			continue
		}
		switch m.Name {
		case "TaskDuration":
			s.at, s.tasks = now, m.Value
			if !prev.at.IsZero() && s.tasks >= prev.tasks && s.at.After(prev.at) {
				s.busy = fmt.Sprintf("%.1f%%", 100*(s.tasks-prev.tasks)/s.at.Sub(prev.at).Seconds())
			}
		case "JSHeapUsedSize":
			s.heap = fmt.Sprintf("%.1f", m.Value/(1<<20))
		}
	}
	return s
}

type browserSample struct {
	process browser.ProcessSample
	rss     int64
	cpu     float64
	valid   bool
}

type measurements struct {
	host          hoststats.CPU
	history       string
	cpu, ram, gpu string
	nvidiaDriver  string
	pages         map[context.Context]pageSample
	browsers      map[int]browserSample
}

// Sample once per browser PID, even when multiple accounts share it.
// Keep DevTools and GPU probes off the terminal event loop.
func measure(ctx context.Context, rows []accountState, prev measurements) measurements {
	m := measurements{host: hoststats.ReadCPU(), pages: make(map[context.Context]pageSample), browsers: make(map[int]browserSample)}
	m.cpu = m.host.Usage(prev.host)
	if version, err := os.ReadFile("/sys/module/nvidia/version"); err == nil {
		m.nvidiaDriver = strings.TrimSpace(string(version))
	}
	m.history = cpuHistory(prev.history, m.cpu)
	var wg sync.WaitGroup
	wg.Go(func() { m.ram, m.gpu = hoststats.Resources(ctx) })
	var mu sync.Mutex
	seen := make(map[int]bool)
	for _, r := range rows {
		if r.ctx == nil {
			continue
		}
		if browser.LiveState(r.state) {
			wg.Go(func() {
				page := samplePage(r.ctx, prev.pages[r.ctx])
				mu.Lock()
				m.pages[r.ctx] = page
				mu.Unlock()
			})
		}
		if seen[r.pid] {
			continue
		}
		seen[r.pid] = true
		wg.Go(func() {
			current, rss, err := browser.SampleProcesses(r.ctx)
			if err != nil {
				return
			}
			cpu, valid := current.Percent(prev.browsers[r.pid].process)
			mu.Lock()
			m.browsers[r.pid] = browserSample{current, rss, cpu, valid}
			mu.Unlock()
		})
	}
	wg.Wait()
	return m
}

func (m measurements) totals(pids map[int]int) (string, string) {
	var cpu float64
	var rss int64
	haveCPU, haveRSS := len(pids) > 0, true
	for pid := range pids {
		b := m.browsers[pid]
		haveCPU = haveCPU && b.valid
		haveRSS = haveRSS && b.rss > 0
		cpu += b.cpu
		rss += b.rss
	}
	pct := "n/a"
	if haveCPU {
		pct = fmt.Sprintf("%.0f%%", cpu)
	}
	if !haveRSS {
		rss = 0
	}
	return pct, browser.FormatRSS(rss)
}
