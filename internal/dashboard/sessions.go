package dashboard

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
	"roblox-cli/resolve"
	"strings"
)

// Only the input loop starts, stops and imports accounts. Each launch gets
// a fresh row so late callbacks cannot overwrite a restarted session.
func (d *Dashboard) start(parent context.Context, i int, launch browser.LaunchFunc) bool {
	old := d.rows[i]
	old.mu.Lock()
	state := old.data
	active := old.cancel != nil && !old.ended && state.state != "Stopped" && state.state != "Failed"
	old.mu.Unlock()
	if active || parent.Err() != nil {
		return false
	}
	ctx, cancel := context.WithCancel(parent)
	account := d.accounts[i]
	token := account.Token
	row := &accountRow{launch: launch, usernameKey: sha256.Sum256([]byte(token)), cancel: cancel, data: accountState{line: state.line, name: state.name, state: "Queued"}}
	d.mu.Lock()
	d.rows[i] = row
	d.mu.Unlock()
	if d.names != nil {
		go d.names.resolve(token)
	}
	d.sessions.Go(func() {
		defer cancel()
		s := browser.Quiet(row)
		s.Name = account.Label()
		if s.Name == "" {
			s.Name = fmt.Sprintf("line-%d", account.Line)
		}
		if err := browser.LaunchOne(ctx, d.starting, token, s, launch); err != nil {
			row.Status("Failed", nil)
		} else {
			row.Status("Stopped", nil)
		}
		row.mu.Lock()
		row.ended = true
		row.mu.Unlock()
	})
	return true
}

func (d *Dashboard) stop(i int) {
	row := d.rows[i]
	row.mu.Lock()
	cancel := row.cancel
	if cancel != nil && !row.ended && row.data.state != "Stopped" && row.data.state != "Failed" {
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
	// Skip group members whose cached lookup says the session expired, and
	// refuse any other file. Group members are not looked up beforehand, so
	// only cached results count.
	var skipped []string
	kept := found[:0]
	for _, a := range found {
		if d.names == nil || !expiredLookup(d.names.current(sha256.Sum256([]byte(a.Token)))) {
			kept = append(kept, a)
			continue
		}
		if filepath.Ext(path) != ".tokens" {
			return 0, 0, fmt.Errorf("%s: %w, launch refused", filepath.Base(path), resolve.ErrExpired)
		}
		skipped = append(skipped, a.Label())
	}
	found = kept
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
	if len(skipped) > 0 {
		return first, started, fmt.Errorf("skipped %d expired: %s", len(skipped), strings.Join(skipped, ", "))
	}
	return first, started, nil
}
