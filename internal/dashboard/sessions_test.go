package dashboard

import (
	"context"
	"errors"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"

	"testing"
	"testing/synctest"
)

func TestStopRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		d := New([]accounts.Account{{Line: 1, Token: "one"}, {Line: 2, Token: "two"}})
		calls := make(chan string, 5)
		launch := func(ctx context.Context, token string, logs browser.Session, ready func()) error {
			calls <- token
			logs.Report.Status("Running", nil)
			ready()
			<-ctx.Done()
			return ctx.Err()
		}
		d.start(ctx, 0, launch)
		d.start(ctx, 1, launch)
		d.start(ctx, 0, launch)
		synctest.Wait()
		if len(calls) != 2 {
			t.Fatal("duplicate launch")
		}
		old := d.rows[0]
		d.stop(0)
		synctest.Wait()
		rows := d.snapshot()
		if rows[0].state != "Stopped" || rows[1].state != "Running" {
			t.Fatal(rows)
		}
		d.start(ctx, 0, launch)
		synctest.Wait()
		old.SetName("late update")
		rows = d.snapshot()
		if len(calls) != 3 || rows[0].state != "Running" || rows[0].name != "" {
			t.Fatal(rows)
		}
		d.stop(0)
		d.stop(1)
		d.sessions.Wait()
		d.start(ctx, 1, launch)
		synctest.Wait()
		if len(calls) != 4 || d.snapshot()[1].state != "Running" {
			t.Fatal(d.snapshot())
		}
		cancel()
		d.sessions.Wait()
	})
}

func TestCancelQueuedAndRetryFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		d := New([]accounts.Account{{Line: 1}, {Line: 2}, {Line: 3}})
		block := func(ctx context.Context, _ string, _ browser.Session, _ func()) error { <-ctx.Done(); return ctx.Err() }
		d.start(ctx, 0, block)
		d.start(ctx, 1, block)
		synctest.Wait()
		fail := func(context.Context, string, browser.Session, func()) error { return errors.New("failed") }
		d.start(ctx, 2, fail)
		synctest.Wait()
		if d.snapshot()[2].state != "Queued" {
			t.Fatal(d.snapshot())
		}
		d.stop(2)
		d.stop(0)
		synctest.Wait()
		if d.snapshot()[2].state != "Stopped" {
			t.Fatal(d.snapshot())
		}
		d.start(ctx, 2, fail)
		synctest.Wait()
		if d.snapshot()[2].state != "Failed" {
			t.Fatal(d.snapshot())
		}
		d.start(ctx, 2, block)
		synctest.Wait()
		if r := d.snapshot()[2]; r.state != "Resolving" || r.failure != "" {
			t.Fatal(r)
		}
		cancel()
		d.sessions.Wait()
	})
}
