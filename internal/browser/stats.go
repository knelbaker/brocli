package browser

import (
	"context"
	"fmt"
	"os"
	"roblox-cli/internal/hoststats"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/systeminfo"
	"github.com/chromedp/chromedp"
)

// Stats counts running sessions and browser processes, and samples tracked
// windows for --stats reports.
type Stats struct {
	active, browsers atomic.Int64
	mu               sync.Mutex
	windows          []trackedWindow
}

// Browsers is the number of browser processes currently running.
func (s *Stats) Browsers() int64 { return s.browsers.Load() }

// Monitor prints host and per-browser usage every 10 seconds until ctx ends.
func (s *Stats) Monitor(ctx context.Context, total int) {
	var previous map[int]ProcessSample
	round := 0
	prev := hoststats.ReadCPU()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			now := hoststats.ReadCPU()
			ram, gpu := hoststats.Resources(ctx)
			if ctx.Err() != nil {
				return
			}
			fmt.Printf("[stats] sessions %d/%d | browsers %d | host CPU %s RAM %s | %s\n", s.active.Load(), total, s.browsers.Load(), now.Usage(prev), ram, gpu)
			prev = now
			previous = s.reportBrowsers(previous, round)
			round++
		}
	}
}

type trackedWindow struct {
	ctx     context.Context
	session Session
	pid     int
}

func (s *Stats) track(ctx context.Context, session Session) func() {
	pid := chromedp.FromContext(ctx).Browser.Process().Pid
	s.mu.Lock()
	s.windows = append(s.windows, trackedWindow{ctx, session, pid})
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.windows = slices.DeleteFunc(s.windows, func(w trackedWindow) bool { return w.ctx == ctx })
	}
}

// ProcessSample is the CPU time of each process in one browser.
type ProcessSample struct {
	at  time.Time
	cpu map[int64]float64
}

func (s ProcessSample) usage(prev ProcessSample) string {
	pct, ok := s.Percent(prev)
	if !ok {
		return "n/a"
	}
	return fmt.Sprintf("%.0f%%", pct)
}

// Percent is CPU use since prev, summed over processes, where 100 is one core.
func (s ProcessSample) Percent(prev ProcessSample) (float64, bool) {
	elapsed := s.at.Sub(prev.at).Seconds()
	if prev.at.IsZero() || elapsed <= 0 {
		return 0, false
	}
	var seconds float64
	for pid, current := range s.cpu {
		if before, ok := prev.cpu[pid]; ok && current >= before {
			seconds += current - before
		}
	}
	return 100 * seconds / elapsed, true
}

// SampleProcesses reads CPU time for the browser that owns parent, and the
// summed resident memory of its processes in KiB.
func SampleProcesses(parent context.Context) (ProcessSample, int64, error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	result, err := chromedp.CallBrowser(ctx, systeminfo.GetProcessInfo, cdp.Empty{})
	if err != nil {
		return ProcessSample{}, 0, err
	}
	sample := ProcessSample{time.Now(), make(map[int64]float64)}
	var rss int64
	for _, proc := range result.ProcessInfo {
		if proc == nil || proc.ID <= 0 {
			continue
		}
		sample.cpu[proc.ID] = proc.CPUTime
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", proc.ID))
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "VmRSS:") {
				var kb int64
				fmt.Sscanf(line, "VmRSS: %d", &kb)
				rss += kb
				break
			}
		}
	}
	return sample, rss, nil
}

// FormatRSS formats KiB as MiB, or "n/a" for zero.
func FormatRSS(kb int64) string {
	if kb == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%d MiB", kb/1024)
}

// Sample Chromium compositor output, including changes made by workers.
// Discard the tiny frames immediately. The initial snapshot isn't an update.
func sampleFrames(parent context.Context, duration time.Duration) (float64, error) {
	ctx, cancel := context.WithTimeout(parent, duration)
	defer cancel()
	events := chromedp.Events(ctx, page.ScreencastFrame)
	_, err := chromedp.Call(ctx, page.StartScreencast, page.StartScreencastParams{
		Format: page.StartScreencastFormatJpeg, MaxWidth: 16, MaxHeight: 9,
	})
	if err != nil {
		return 0, err
	}
	defer func() {
		stop, done := context.WithTimeout(parent, time.Second)
		defer done()
		chromedp.Call(stop, page.StopScreencast, cdp.Empty{})
	}()
	count := 0
	for frame, err := range events {
		if err != nil {
			if ctx.Err() == nil {
				return 0, err
			}
			break
		}
		count++
		if _, err := chromedp.Call(ctx, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: frame.SessionID}); err != nil {
			if ctx.Err() == nil {
				return 0, err
			}
			break
		}
	}
	if parent.Err() != nil {
		return 0, parent.Err()
	}
	return float64(max(0, count-1)) / duration.Seconds(), nil
}

// Rotate through one window per browser per interval. No lock is held
// during a DevTools call or while a browser shuts down.
func (s *Stats) reportBrowsers(previous map[int]ProcessSample, round int) map[int]ProcessSample {
	s.mu.Lock()
	groups := make(map[int][]trackedWindow)
	for _, w := range s.windows {
		groups[w.pid] = append(groups[w.pid], w)
	}
	s.mu.Unlock()
	next := make(map[int]ProcessSample)
	for pid, windows := range groups {
		w := windows[round%len(windows)]
		current, rss, err := SampleProcesses(w.ctx)
		if err != nil {
			continue
		}
		next[pid] = current
		fmt.Printf("[stats] browser %d | sessions %d | CPU %s | summed RSS %s\n", pid, len(windows), current.usage(previous[pid]), FormatRSS(rss))
		go func() {
			if rate, err := sampleFrames(w.ctx, 2*time.Second); err == nil {
				w.session.Out.Printf("[stats] browser %d | sampled compositor %.1f FPS\n", pid, rate)
			}
		}()
	}
	return next
}
