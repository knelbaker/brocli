package dashboard

import (
	"context"
	"errors"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestPickerUsernames(t *testing.T) {
	dir := t.TempDir()
	saveFixture(t, dir, "a.token", "private-one")
	saveFixture(t, dir, "b.token", "private-two")
	saveFixture(t, dir, "c.token", "bad token")
	saveFixture(t, dir, "team.tokens", "a.token\nb.token")
	cache := newUsernameCache(t.Context())
	var calls atomic.Int32
	cache.lookup = func(_ context.Context, token string) (string, error) {
		calls.Add(1)
		if token == "private-one" {
			return "Alice", nil
		}
		return "", errors.New("HTTP 429")
	}
	p := filePicker{cache: cache}
	refresh := func() {
		p.open(dir)
		for range 3 {
			select {
			case r := <-p.results:
				p.names[r.index] = r.name
			case <-time.After(2 * time.Second):
				t.Fatal("missing lookup")
			}
		}
	}
	refresh()
	frame := p.view(56, 12)
	for _, want := range []string{"USERNAME", "FILE", "Alice", "a.token", "HTTP 429", "b.token", "Invalid file", "team.tokens"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("missing %s in %s", want, frame)
		}
	}
	if strings.Contains(frame, "private-") || calls.Load() != 2 {
		t.Fatal("unexpected credential display or requests")
	}
	refresh()
	if calls.Load() != 3 {
		t.Fatal("expected only failed lookup to retry")
	}
	saveFixture(t, dir, "a.token", "other")
	refresh()
	if strings.Contains(p.view(80, 20), "Alice") {
		t.Fatal("old username persisted after file change")
	}
}

func TestQueuedUsername(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		d := New([]accounts.Account{{Source: "a.token", Token: "private-one"}})
		d.names = newUsernameCache(ctx)
		d.names.lookup = func(context.Context, string) (string, error) { return "Alice", nil }
		d.starting <- struct{}{}
		d.starting <- struct{}{}
		d.start(ctx, 0, func(context.Context, string, browser.Session, func()) error { t.Error("unexpected launch"); return nil })
		synctest.Wait()
		row := d.snapshot()[0]
		if row.name != "Alice" || row.state != "Queued" {
			t.Fatal(row)
		}
		cancel()
		d.sessions.Wait()
	})
}

func TestRunningUsernameRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		d := New([]accounts.Account{{Source: "a.token", Token: "private-one"}})
		d.names = newUsernameCache(ctx)
		calls := 0
		d.names.lookup = func(context.Context, string) (string, error) {
			calls++
			if calls == 1 {
				return "", errors.New("HTTP 401")
			}
			return "Alice", nil
		}
		d.start(ctx, 0, func(ctx context.Context, _ string, logs browser.Session, ready func()) error {
			logs.Report.Status("Running", nil)
			ready()
			<-ctx.Done()
			return ctx.Err()
		})
		synctest.Wait()
		frame := renderDashboard(d.snapshot(), measurements{}, 0, 80, 24, "")
		if !strings.Contains(frame, "HTTP 401") || !strings.Contains(frame, "r retry") || strings.Contains(frame, "private-one") {
			t.Fatal(frame)
		}
		d.names.resolve("private-one")
		row := d.snapshot()[0]
		if row.state != "Running" || row.name != "Alice" || row.usernameProblem != "" {
			t.Fatal(row)
		}
		cancel()
		d.sessions.Wait()
	})
}
