package dashboard

import (
	"context"
	"crypto/sha256"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
)

// Only the input loop starts, stops and imports accounts. Each launch gets
// a fresh row so late callbacks cannot overwrite a restarted session.
func (d *Dashboard) start(parent context.Context, i int, launch browser.LaunchFunc) bool {
	old := d.rows[i]
	old.mu.Lock()
	state := old.data
	active := old.cancel != nil && state.state != "Stopped" && state.state != "Failed"
	old.mu.Unlock()
	if active || parent.Err() != nil {
		return false
	}
	ctx, cancel := context.WithCancel(parent)
	token := d.accounts[i].Token
	row := &accountRow{usernameKey: sha256.Sum256([]byte(token)), cancel: cancel, data: accountState{line: state.line, name: state.name, state: "Queued"}}
	d.mu.Lock()
	d.rows[i] = row
	d.mu.Unlock()
	if d.names != nil {
		go d.names.resolve(token)
	}
	d.sessions.Go(func() {
		defer cancel()
		if err := browser.LaunchOne(ctx, d.starting, token, browser.Quiet(row), launch); err != nil {
			row.Status("Failed", nil)
		} else {
			row.Status("Stopped", nil)
		}
	})
	return true
}

func (d *Dashboard) stop(i int) {
	row := d.rows[i]
	row.mu.Lock()
	cancel := row.cancel
	if cancel != nil && row.data.state != "Stopped" && row.data.state != "Failed" {
		row.data.state = "Stopping"
	}
	row.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Reuse rows across overlapping groups. Active sessions are never replaced.
func (d *Dashboard) spawn(ctx context.Context, path string, launch browser.LaunchFunc) (int, int, error) {
	found, err := accounts.Load(path)
	if err != nil {
		return 0, 0, err
	}
	byToken := make(map[string]int)
	for i, a := range d.accounts {
		byToken[a.Token] = i
	}
	first, started := -1, 0
	for _, a := range found {
		i, exists := byToken[a.Token]
		if !exists {
			d.mu.Lock()
			i = len(d.rows)
			a.Line = i + 1
			d.accounts = append(d.accounts, a)
			d.rows = append(d.rows, &accountRow{data: accountState{line: a.Line, name: a.Label(), state: "Stopped"}})
			d.mu.Unlock()
			byToken[a.Token] = i
		}
		if first < 0 {
			first = i
		}
		if d.start(ctx, i, launch) {
			if started == 0 {
				first = i
			}
			started++
		}
	}
	return first, started, nil
}
