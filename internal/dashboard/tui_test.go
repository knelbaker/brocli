package dashboard

import (
	"context"
	"errors"
	"regexp"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/chromedp/cdproto/performance"
)

func TestPageMetrics(t *testing.T) {
	now := time.Now()
	data := []*performance.Metric{{Name: "TaskDuration", Value: 2}, {Name: "JSHeapUsedSize", Value: 3 << 20}}
	a := pageMetrics(data, pageSample{}, now)
	if a.busy != "" || a.heap != "3.0" {
		t.Fatal(a)
	}
	data[0].Value = 2.5
	b := pageMetrics(data, a, now.Add(2*time.Second))
	if b.busy != "25.0%" {
		t.Fatal(b)
	}
	if c := pageMetrics(data, b, now); c.busy != "" {
		t.Fatal(c)
	}
}

func TestDashboardSharedTotals(t *testing.T) {
	rows := []accountState{{line: 2, pid: 123, state: "Running", name: "Alice"}, {line: 3, pid: 123, state: "Running", name: "Bob"}, {line: 9, pid: 456, state: "Loading"}}
	m := measurements{browsers: map[int]browserSample{
		123: {rss: 4096, cpu: 75, valid: true}, 456: {rss: 2048, cpu: 50, valid: true},
	}}
	frame := renderDashboard(rows, m, 0, 80, 24, "")
	for _, s := range []string{"2/3 running", "2 browsers", "125%", "6 MiB", "Alice", "Bob", "75%", "4 MiB"} {
		if !strings.Contains(frame, s) {
			t.Fatalf("missing %q in %s", s, frame)
		}
	}
	delete(m.browsers, 456)
	frame = renderDashboard(rows, m, 2, 56, 10, "")
	if strings.Contains(frame, "Alice") || !strings.Contains(frame, "line 9") || !strings.Contains(frame, "CPU n/a") || !strings.Contains(frame, "RSS n/a") {
		t.Fatal(frame)
	}
}

func TestDashboardLifecycle(t *testing.T) {
	list := []accounts.Account{{Line: 3, Token: "private-token"}, {Line: 5, Token: "other-token"}}
	d := New(list)
	if d.snapshot()[0].state != "Queued" {
		t.Fatal(d.snapshot())
	}
	launch := func(ctx context.Context, token string, logs browser.Session, ready func()) error {
		logs.Out.Println(token)
		ready()
		if token == list[0].Token {
			return errors.New("test failure")
		}
		logs.Report.SetName("Bob\033[2J")
		return nil
	}
	for i := range list {
		d.start(t.Context(), i, launch)
	}
	d.sessions.Wait()
	rows := d.snapshot()
	if rows[0].state != "Failed" || rows[1].state != "Stopped" {
		t.Fatal(rows)
	}
	frame := renderDashboard(rows, measurements{}, 0, 80, 24, "")
	if strings.Contains(frame, "token") || strings.Contains(frame, "\033[2J") || !strings.Contains(frame, "Failed while resolving") {
		t.Fatal(frame)
	}
}

func TestDashboardSizes(t *testing.T) {
	strip := regexp.MustCompile("\033\\[[0-9;]*[mHJK]")
	rows := []accountState{{line: 103, pid: 1234567, name: "LongAccountName", state: "Running", ctx: t.Context()}}
	m := measurements{pages: map[context.Context]pageSample{t.Context(): {busy: "50.0%", heap: "1234.5"}}, history: strings.Repeat("▆", 24)}
	for _, size := range [][2]int{{56, 10}, {75, 15}, {76, 16}, {80, 24}, {140, 40}} {
		w, h := size[0], size[1]
		frame := strip.ReplaceAllString(renderDashboard(rows, m, 0, w, h, ""), "")
		lines := strings.Split(frame, "\r\n")
		if len(lines) != h || !strings.Contains(frame, "JS MiB") || !strings.Contains(frame, "1234.5") || !utf8.ValidString(frame) {
			t.Fatalf("%v: %s", size, frame)
		}
		for _, line := range lines[:h-1] {
			if utf8.RuneCountInString(line) != w-1 {
				t.Fatalf("%v: %q", size, line)
			}
		}
		if w >= 76 && (!strings.Contains(frame, "━━━━") || !strings.Contains(frame, m.history)) {
			t.Fatal(frame)
		}
	}
}

func TestHostHistory(t *testing.T) {
	history := strings.Repeat("▁", 24)
	history = cpuHistory(cpuHistory(history, "100%"), "n/a")
	if !strings.HasSuffix(history, "█·") || utf8.RuneCountInString(history) != 24 {
		t.Fatal(history)
	}
}

func TestDashboardTitle(t *testing.T) {
	d := New([]accounts.Account{{Line: 1}, {Line: 2}})
	row := d.rows[0]
	row.SetPlace("123", "")
	row.SetAdapter("nvidia blackwell")
	header := func(i, width int) string {
		frame := renderDashboard(d.snapshot(), measurements{nvidiaDriver: "620.73.04"}, i, width, 10, "")
		line, _, _ := strings.Cut(frame, "\r\n")
		return line
	}
	for _, want := range []string{"nvidia blackwell", "Driver 620.73.04"} {
		if !strings.Contains(header(0, 80), want) {
			t.Fatal(header(0, 80))
		}
	}
	d.rows[1].SetPlace("123", "Brookhaven")
	if strings.Contains(header(0, 56), "123") || strings.Contains(header(1, 56), "Brookhaven") {
		t.Fatal("place shown in header")
	}
	rows := d.snapshot()
	rows[0].state = "Running"
	if !strings.Contains(renderDashboard(rows, measurements{}, 0, 80, 24, ""), "In Game: Brookhaven") {
		t.Fatal("missing place name from another account in the same place")
	}
	d.rows[1].SetPlace("456", "Game\033[2J\n"+strings.Repeat("🎮", 40))
	d.rows[1].SetAdapter("google swiftshader")
	rows = d.snapshot()
	rows[1].state = browser.StateInGame
	frame := renderDashboard(rows, measurements{}, 1, 80, 24, "")
	if !strings.Contains(frame, "In Game: Game [2J 🎮") || strings.Contains(frame, "\033[2J") || !utf8.ValidString(frame) {
		t.Fatal(frame)
	}
	line := header(1, 56)
	if !strings.Contains(line, "google swiftshader") || strings.Contains(line, "Driver") || strings.Contains(line, "\033[2J") || strings.Contains(line, "\n") || !utf8.ValidString(line) {
		t.Fatal(line)
	}
}

func TestInGameLabel(t *testing.T) {
	strip := regexp.MustCompile("\033\\[[0-9;]*[mHJK]")
	rows := []accountState{
		{line: 1, pid: 1, name: "Alice", state: "Running", placeID: "5208655184", placeName: "Sky Park", ctx: t.Context()},
		{line: 2, pid: 1, name: "Bob", state: browser.StateInGame, placeID: "3016661674", placeName: "Moon Base"},
		{line: 3, name: "Carol", state: "Running"},
		{line: 4, name: "Dan", state: browser.StateTeleporting},
	}
	for _, size := range [][2]int{{56, 10}, {80, 24}, {140, 40}} {
		w, h := size[0], size[1]
		frame := strip.ReplaceAllString(renderDashboard(rows, measurements{}, 0, w, h, ""), "")
		lines := strings.Split(frame, "\r\n")
		if strings.Contains(lines[0], "Sky Park") || strings.Contains(frame, "5208655184") || strings.Contains(frame, "3016661674") {
			t.Fatalf("%v: unexpected place in header or numeric place ID in frame: %s", size, frame)
		}
		for _, line := range lines[:h-1] {
			if utf8.RuneCountInString(line) != w-1 {
				t.Fatalf("%v: line width %d: %q", size, utf8.RuneCountInString(line), line)
			}
		}
		if w >= 80 {
			for _, want := range []string{"In Game: Sky Park", "In Game: Moon Base", "In Game ", "Teleporting"} {
				if !strings.Contains(frame, want) {
					t.Fatalf("%v: missing %q in\n%s", size, want, frame)
				}
			}
			if strings.Contains(frame, "Running") {
				t.Fatalf("%v: still shows Running:\n%s", size, frame)
			}
		}
	}
}
