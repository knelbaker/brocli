package main

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestKeepGameActive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var count atomic.Int32
		d := newDashboard([]account{{line: 1}})
		row := d.rows[0]
		row.status("Running", nil)
		check := func(want string) {
			t.Helper()
			frame := renderDashboard(d.snapshot(), measurements{}, 0, 80, 24, "")
			if !strings.Contains(frame, want) {
				t.Fatalf("expected %q in %s", want, frame)
			}
		}
		go row.keepGameActive(ctx, func(context.Context) { count.Add(1) })
		synctest.Wait()
		for i := 0; i < 2; i++ {
			check("15:00")
			time.Sleep(15*time.Minute - time.Second)
			synctest.Wait()
			check("00:01")
			if clicks := int(count.Load()); clicks != i {
				t.Fatalf("got %d clicks before interval %d ended", clicks, i+1)
			}
			time.Sleep(time.Second)
			synctest.Wait()
			if clicks := int(count.Load()); clicks != i+1 {
				t.Fatalf("got %d clicks after %d intervals", clicks, i+1)
			}
		}
		cancel()
		synctest.Wait()
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		if clicks := int(count.Load()); clicks != 2 {
			t.Fatal("clicked after session ended")
		}
	})
}

func TestAccountCountdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDashboard([]account{{line: 1}, {line: 2}})
		for i, row := range d.rows {
			row.status("Running", nil)
			row.scheduleClick(time.Now().Add(keepaliveInterval))
			if i == 0 {
				time.Sleep(90 * time.Second)
			}
		}
		time.Sleep(500 * time.Millisecond)
		for _, width := range []int{56, 65, 80} {
			frame := renderDashboard(d.snapshot(), measurements{}, 0, width, 16, "")
			for _, want := range []string{"ANTI-AFK", "13:30", "15:00"} {
				if !strings.Contains(frame, want) {
					t.Fatalf("missing %s in %s", want, frame)
				}
			}
		}
		d.rows[0].status("Stopped", nil)
		if d.snapshot()[0].clickIn != 0 {
			t.Fatal("stopped account still counting down")
		}
	})
}
