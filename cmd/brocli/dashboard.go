package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/performance"
	"github.com/chromedp/chromedp"
)

type dashboard struct {
	mu       sync.RWMutex // protects the row list while the sampler reads it
	rows     []*accountRow
	accounts []account
	starting chan struct{}
	sessions sync.WaitGroup
	names    *usernameCache
}

type accountRow struct {
	mu          sync.Mutex
	data        accountState
	nextClick   time.Time
	usernameKey [32]byte
	cancel      context.CancelFunc
}

type accountState struct {
	line, pid                   int
	clickIn                     time.Duration
	name, state, failure        string
	usernameProblem             string
	placeID, placeName, adapter string
	ctx                         context.Context
}

func newDashboard(accounts []account) *dashboard {
	d := &dashboard{accounts: accounts, starting: make(chan struct{}, 2)}
	for i, a := range accounts {
		if a.source != "" {
			a.line = i + 1
		}
		row := &accountRow{data: accountState{line: a.line, name: a.label(), state: "Queued"}}
		d.rows = append(d.rows, row)
	}
	return d
}

func (r *accountRow) status(state string, ctx context.Context) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.data.state == "Stopping" {
		if state != "Failed" && state != "Stopped" {
			return
		}
		state = "Stopped"
	}
	if state == "Failed" {
		r.data.failure = "Failed while " + strings.ToLower(r.data.state)
		if r.data.state == "Running" {
			r.data.failure = "Browser closed unexpectedly"
		}
	}
	r.data.state, r.data.ctx, r.data.pid = state, ctx, 0
	if ctx != nil {
		r.data.pid = chromedp.FromContext(ctx).Browser.Process().Pid
	}
}

func (r *accountRow) setPlace(id, name string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data.placeID, r.data.placeName = id, name
}

func (r *accountRow) setAdapter(adapter string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data.adapter = adapter
}

func (r *accountRow) setName(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data.name = name
}

func (r *accountRow) scheduleClick(next time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextClick = next
}

func (d *dashboard) snapshot() []accountState {
	d.mu.RLock()
	defer d.mu.RUnlock()
	states := make([]accountState, len(d.rows))
	now := time.Now()
	for i, row := range d.rows {
		row.mu.Lock()
		states[i] = row.data
		if row.data.state == "Running" && !row.nextClick.IsZero() {
			// Round up so the last second stays visible until the attempt.
			left := max(0, row.nextClick.Sub(now))
			states[i].clickIn = (left + time.Second - 1).Truncate(time.Second)
		}
		row.mu.Unlock()
		if d.names != nil {
			result := d.names.current(row.usernameKey)
			if result.name != "" {
				states[i].name = result.name
			} else if states[i].name == d.accounts[i].label() {
				states[i].usernameProblem = result.problem
			}
		}
	}
	return states
}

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
	process processSample
	rss     int64
	cpu     float64
	valid   bool
}

type measurements struct {
	host          cpuSample
	history       string
	cpu, ram, gpu string
	nvidiaDriver  string
	pages         map[context.Context]pageSample
	browsers      map[int]browserSample
}

// Sample once per browser PID, even when multiple accounts share it.
// Keep DevTools and GPU probes off the terminal event loop.
func measure(ctx context.Context, rows []accountState, prev measurements) measurements {
	m := measurements{host: readCPU(), pages: make(map[context.Context]pageSample), browsers: make(map[int]browserSample)}
	m.cpu = m.host.usage(prev.host)
	if version, err := os.ReadFile("/sys/module/nvidia/version"); err == nil {
		m.nvidiaDriver = strings.TrimSpace(string(version))
	}
	m.history = cpuHistory(prev.history, m.cpu)
	var wg sync.WaitGroup
	wg.Go(func() { m.ram, m.gpu = hostResources(ctx) })
	var mu sync.Mutex
	seen := make(map[int]bool)
	for _, r := range rows {
		if r.ctx == nil {
			continue
		}
		if r.state == "Running" {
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
			current, rss, err := sampleProcesses(r.ctx)
			if err != nil {
				return
			}
			cpu, valid := current.percent(prev.browsers[r.pid].process)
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
	return pct, formatRSS(rss)
}

// Preserve failure context after the alternate screen closes.
func (d *dashboard) failures(err error) error {
	var lines []string
	for _, r := range d.snapshot() {
		if r.failure != "" {
			lines = append(lines, fmt.Sprintf("line %d: %s", r.line, r.failure))
		}
	}
	if len(lines) == 0 {
		return err
	}
	return fmt.Errorf("%w\n%s", err, strings.Join(lines, "\n"))
}
