package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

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
