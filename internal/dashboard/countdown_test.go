package dashboard

import (
	"roblox-cli/internal/accounts"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestAccountCountdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := New([]accounts.Account{{Line: 1}, {Line: 2}})
		for i, row := range d.rows {
			row.Status("Running", nil)
			row.ScheduleClick(time.Now().Add(15 * time.Minute)) // the browser keep-alive interval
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
		d.rows[0].Status("Stopped", nil)
		if d.snapshot()[0].clickIn != 0 {
			t.Fatal("stopped account still counting down")
		}
	})
}
