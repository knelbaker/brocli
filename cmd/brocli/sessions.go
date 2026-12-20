package main

import (
	"context"
	"crypto/sha256"
	"io"
	"log"
	"path/filepath"
)

// Only the input loop starts, stops and imports accounts. Each launch gets
// a fresh row so late callbacks cannot overwrite a restarted session.
func (d *dashboard) start(parent context.Context, i int, launch launchFunc) bool {
	old := d.rows[i]
	old.mu.Lock()
	state := old.data
	active := old.cancel != nil && state.state != "Stopped" && state.state != "Failed"
	old.mu.Unlock()
	if active || parent.Err() != nil {
		return false
	}
	ctx, cancel := context.WithCancel(parent)
	token := d.accounts[i].token
	row := &accountRow{usernameKey: sha256.Sum256([]byte(token)), cancel: cancel, data: accountState{line: state.line, name: state.name, state: "Queued"}}
	d.mu.Lock()
	d.rows[i] = row
	d.mu.Unlock()
	if d.names != nil {
		go d.names.resolve(token)
	}
	d.sessions.Go(func() {
		defer cancel()
		logger := log.New(io.Discard, "", 0)
		logs := sessionLog{out: logger, err: logger, row: row}
		if err := launchOne(ctx, d.starting, token, logs, launch); err != nil {
			row.status("Failed", nil)
		} else {
			row.status("Stopped", nil)
		}
	})
	return true
}

func (d *dashboard) stop(i int) {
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

func (a account) label() string {
	if a.source == "" {
		return ""
	}
	return filepath.Base(a.source)
}

// Reuse rows across overlapping groups. Active sessions are never replaced.
func (d *dashboard) spawn(ctx context.Context, path string, launch launchFunc) (int, int, error) {
	accounts, err := loadAccounts(path)
	if err != nil {
		return 0, 0, err
	}
	byToken := make(map[string]int)
	for i, a := range d.accounts {
		byToken[a.token] = i
	}
	first, started := -1, 0
	for _, a := range accounts {
		i, exists := byToken[a.token]
		if !exists {
			d.mu.Lock()
			i = len(d.rows)
			a.line = i + 1
			d.accounts = append(d.accounts, a)
			d.rows = append(d.rows, &accountRow{data: accountState{line: a.line, name: a.label(), state: "Stopped"}})
			d.mu.Unlock()
			byToken[a.token] = i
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
