// Package dashboard is the interactive terminal UI: an account file picker
// and a live table of sessions with host and browser usage.
package dashboard

import (
	"context"
	"fmt"
	"io"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/chromedp"
)

// Dashboard tracks one row per account. Only its input loop starts, stops
// and imports accounts.
type Dashboard struct {
	mu                  sync.RWMutex // protects the row list while the sampler reads it
	rows                []*accountRow
	accounts            []accounts.Account
	DestinationLauncher func(bool, string) browser.LaunchFunc
	starting            chan struct{}
	sessions            sync.WaitGroup
	names               *usernameCache

	// ActionsDir holds the .js action scripts the action menu offers.
	ActionsDir    string
	actionResults chan actionResult
	// ActionLog, if set, opens the action log of the account whose console
	// log is named after name.
	ActionLog func(name string) (io.WriteCloser, error)
}

type accountRow struct {
	launch      browser.LaunchFunc // reuse this destination on restart
	mu          sync.Mutex
	data        accountState
	nextClick   time.Time
	usernameKey [32]byte
	cancel      context.CancelFunc
	// actionCancel is set while an action runs on this account.
	actionCancel context.CancelFunc
	ended        bool // the session's launch has returned
}

type accountState struct {
	line, pid                   int
	clickIn                     time.Duration
	name, state, failure        string
	usernameProblem             string
	placeID, placeName, adapter string
	action, actionLog           string // running action's name and its last log line
	ctx                         context.Context
}

// New returns a dashboard that will launch list when it runs.
func New(list []accounts.Account) *Dashboard {
	d := &Dashboard{accounts: list, starting: make(chan struct{}, 2), actionResults: make(chan actionResult, 64)}
	for i, a := range list {
		if a.Source != "" {
			a.Line = i + 1
		}
		row := &accountRow{data: accountState{line: a.Line, name: a.Label(), state: "Queued"}}
		d.rows = append(d.rows, row)
	}
	return d
}

// accountRow implements browser.Reporter for one session.
var _ browser.Reporter = (*accountRow)(nil)

// accountRow implements browser.Reporter for one session.
var _ browser.Reporter = (*accountRow)(nil)

func (r *accountRow) Status(state string, ctx context.Context) {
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
	// The page watcher's states stay shown until the person stops the row.
	signedOut := r.data.state == browser.StateSignedOut || r.data.state == browser.StateChallenge
	if signedOut && state != "Failed" {
		return
	}
	if state == "Failed" {
		if r.data.failure == "" {
			r.data.failure = "Failed while " + strings.ToLower(r.data.state)
			if browser.LiveState(r.data.state) {
				r.data.failure = "Browser closed unexpectedly"
			}
		}
		if signedOut {
			state = r.data.state
		}
	}
	r.data.state, r.data.ctx, r.data.pid = state, ctx, 0
	if ctx != nil {
		r.data.pid = chromedp.FromContext(ctx).Browser.Process().Pid
	}
}

func (r *accountRow) End(state, reason string, ctx context.Context) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.data.state != "Stopping" && r.data.failure == "" {
		r.data.failure = reason
	}
	cancelAction := r.actionCancel
	r.mu.Unlock()
	// An action ends with the page.
	if cancelAction != nil {
		cancelAction()
	}
	r.Status(state, ctx)
}

func (r *accountRow) Presence(state string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if browser.LiveState(r.data.state) {
		r.data.state = state
	}
}

func (r *accountRow) SetPlace(id, name string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data.placeID, r.data.placeName = id, name
}

func (r *accountRow) SetAdapter(adapter string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data.adapter = adapter
}

func (r *accountRow) SetName(name string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data.name = name
}

func (r *accountRow) ScheduleClick(next time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextClick = next
}

func (d *Dashboard) snapshot() []accountState {
	d.mu.RLock()
	defer d.mu.RUnlock()
	states := make([]accountState, len(d.rows))
	now := time.Now()
	for i, row := range d.rows {
		row.mu.Lock()
		states[i] = row.data
		if browser.LiveState(row.data.state) && !row.nextClick.IsZero() {
			// Round up so the last second stays visible until the attempt.
			left := max(0, row.nextClick.Sub(now))
			states[i].clickIn = (left + time.Second - 1).Truncate(time.Second)
		}
		row.mu.Unlock()
		if d.names != nil {
			result := d.names.current(row.usernameKey)
			if result.name != "" {
				states[i].name = result.name
			} else if states[i].name == d.accounts[i].Label() {
				states[i].usernameProblem = result.problem
			}
		}
	}
	return states
}

// Preserve failure context after the alternate screen closes.
func (d *Dashboard) failures(err error) error {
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
