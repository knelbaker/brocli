package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/systeminfo"
	"github.com/chromedp/chromedp"
)

type trackedWindow struct {
	ctx  context.Context
	logs sessionLog
	pid  int
}

func (s *sessionStats) track(ctx context.Context, logs sessionLog) func() {
	pid := chromedp.FromContext(ctx).Browser.Process().Pid
	s.mu.Lock()
	s.windows = append(s.windows, trackedWindow{ctx, logs, pid})
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.windows = slices.DeleteFunc(s.windows, func(w trackedWindow) bool { return w.ctx == ctx })
	}
}

type processSample struct {
	at  time.Time
	cpu map[int64]float64
}

func (s processSample) usage(prev processSample) string {
	pct, ok := s.percent(prev)
	if !ok {
		return "n/a"
	}
	return fmt.Sprintf("%.0f%%", pct)
}

func (s processSample) percent(prev processSample) (float64, bool) {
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

func sampleProcesses(parent context.Context) (processSample, int64, error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	result, err := chromedp.CallBrowser(ctx, systeminfo.GetProcessInfo, cdp.Empty{})
	if err != nil {
		return processSample{}, 0, err
	}
	sample := processSample{time.Now(), make(map[int64]float64)}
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

func formatRSS(kb int64) string {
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
func (s *sessionStats) reportBrowsers(previous map[int]processSample, round int) map[int]processSample {
	s.mu.Lock()
	groups := make(map[int][]trackedWindow)
	for _, w := range s.windows {
		groups[w.pid] = append(groups[w.pid], w)
	}
	s.mu.Unlock()
	next := make(map[int]processSample)
	for pid, windows := range groups {
		w := windows[round%len(windows)]
		current, rss, err := sampleProcesses(w.ctx)
		if err != nil {
			continue
		}
		next[pid] = current
		fmt.Printf("[stats] browser %d | sessions %d | CPU %s | summed RSS %s\n", pid, len(windows), current.usage(previous[pid]), formatRSS(rss))
		go func() {
			if rate, err := sampleFrames(w.ctx, 2*time.Second); err == nil {
				w.logs.out.Printf("[stats] browser %d | sampled compositor %.1f FPS\n", pid, rate)
			}
		}()
	}
	return next
}
