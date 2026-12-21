package dashboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
	"roblox-cli/resolve"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/chromedp"
)

func rowState(row *accountRow) string {
	row.mu.Lock()
	defer row.mu.Unlock()
	return row.data.state
}

// The reasons browser.Session.Run gives a row when its page watcher ends a
// session.
var (
	errSignedOut  = errors.New("Roblox showed its sign-in page")
	errChallenge  = errors.New("Roblox showed a challenge page")
	errTabCrashed = errors.New("tab crashed")
)

// pageLaunch reports to the row the way browser.Session.Run does: Running and
// in game once loaded, then, on a trigger, the page watcher's state. A
// headless session or a crashed tab then ends; a visible window stays open
// until the session is stopped.
func pageLaunch(triggers map[string]chan error) browser.LaunchFunc {
	return func(ctx context.Context, token string, s browser.Session, ready func()) error {
		s.Report.Status("Running", nil)
		s.Report.ScheduleClick(time.Now().Add(15 * time.Minute))
		ready()
		s.Report.Presence(browser.StateInGame)
		select {
		case reason := <-triggers[token]:
			switch reason {
			case errTabCrashed:
				s.Report.End("Failed", "Tab crashed", nil)
				return reason
			case errSignedOut:
				s.Report.End(browser.StateSignedOut, reason.Error(), nil)
			case errChallenge:
				s.Report.End(browser.StateChallenge, reason.Error(), nil)
			}
			if strings.HasPrefix(token, "headed") {
				<-ctx.Done()
			}
			return reason
		case <-ctx.Done():
			return nil
		}
	}
}

func TestSignedOutRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		tokens := []string{"headless-one", "headed-two", "headless-three"}
		var list []accounts.Account
		triggers := map[string]chan error{}
		for i, token := range tokens {
			list = append(list, accounts.Account{Line: i + 1, Token: token})
			triggers[token] = make(chan error, 1)
		}
		d := New(list)
		launch := pageLaunch(triggers)
		for i := range tokens {
			d.start(ctx, i, launch)
		}
		synctest.Wait()
		for _, r := range d.snapshot() {
			if r.state != browser.StateInGame {
				t.Fatal(r)
			}
		}
		triggers["headless-one"] <- errSignedOut
		triggers["headed-two"] <- errChallenge
		synctest.Wait()
		rows := d.snapshot()
		if rows[0].state != browser.StateSignedOut || rows[1].state != browser.StateChallenge || rows[2].state != browser.StateInGame {
			t.Fatal(rows)
		}
		if rows[0].clickIn != 0 || rows[1].clickIn != 0 || rows[2].clickIn == 0 {
			t.Fatal("anti-idle countdown shown for a signed out session")
		}
		for _, r := range d.rows[:2] {
			r.Status("Running", nil)
			r.Presence(browser.StateInGame)
			r.Status("Load error", nil)
		}
		rows = d.snapshot()
		if rows[0].state != browser.StateSignedOut || rows[1].state != browser.StateChallenge || !browser.FailedState(rows[0].state) || !browser.FailedState(rows[1].state) {
			t.Fatal(rows)
		}
		// The headless session ended like a load error; the visible window stays open.
		frame := renderDashboard(rows, measurements{}, 0, 80, 24, "")
		if !strings.Contains(frame, browser.StateSignedOut) || !strings.Contains(frame, browser.StateChallenge) || !strings.Contains(frame, errSignedOut.Error()) || strings.Contains(frame, "Failed while") {
			t.Fatal(frame)
		}
		if rows[1].failure != errChallenge.Error() {
			t.Fatal(rows[1])
		}
		if !d.start(ctx, 0, launch) {
			t.Fatal("ended signed out session cannot be restarted")
		}
		if d.start(ctx, 1, launch) {
			t.Fatal("restarted a session whose window is still open")
		}
		synctest.Wait()
		d.stop(1)
		synctest.Wait()
		if rows := d.snapshot(); rows[0].state != browser.StateInGame || rows[1].state != "Stopped" {
			t.Fatal(rows)
		}
		cancel()
		d.sessions.Wait()
	})
}

func TestTabCrashedRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		triggers := map[string]chan error{"headed-one": make(chan error, 1), "headless-two": make(chan error, 1)}
		d := New([]accounts.Account{{Line: 1, Token: "headed-one"}, {Line: 2, Token: "headless-two"}})
		launch := pageLaunch(triggers)
		d.start(ctx, 0, launch)
		d.start(ctx, 1, launch)
		synctest.Wait()
		triggers["headed-one"] <- errTabCrashed
		triggers["headless-two"] <- errTabCrashed
		synctest.Wait()
		for _, r := range d.snapshot() {
			if r.state != "Failed" || r.failure != "Tab crashed" || r.clickIn != 0 {
				t.Fatal(r)
			}
		}
		frame := renderDashboard(d.snapshot(), measurements{}, 0, 80, 24, "")
		if !strings.Contains(frame, "Tab crashed") {
			t.Fatal(frame)
		}
		if !d.start(ctx, 0, launch) {
			t.Fatal("crashed session cannot be restarted")
		}
		synctest.Wait()
		if r := d.snapshot()[0]; r.state != browser.StateInGame || r.failure != "" {
			t.Fatal(r)
		}
		cancel()
		d.sessions.Wait()
	})

	// Other failures keep today's text; a set reason survives Status("Failed").
	row := New([]accounts.Account{{Line: 1}}).rows[0]
	row.Status("Running", nil)
	row.Presence(browser.StateNotInGame)
	row.Status("Failed", nil)
	if row.data.failure != "Browser closed unexpectedly" {
		t.Fatal(row.data)
	}
	row = New([]accounts.Account{{Line: 1}}).rows[0]
	row.Status("Loading", nil)
	row.Status("Failed", nil)
	if row.data.failure != "Failed while loading" {
		t.Fatal(row.data)
	}
	row.Status("Loading", nil)
	row.End("Failed", "Tab crashed", nil)
	row.Status("Failed", nil)
	if row.data.state != "Failed" || row.data.failure != "Failed while loading" {
		t.Fatal(row.data)
	}
}

// Quitting keeps a visible window's sign-in state, so it still counts as failed.
func TestSignedOutSurvivesQuit(t *testing.T) {
	row := New([]accounts.Account{{Line: 1}}).rows[0]
	row.Status(browser.StateSignedOut, nil)
	row.Status("Stopped", nil)
	if state := rowState(row); state != browser.StateSignedOut {
		t.Fatal(state)
	}

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		triggers := map[string]chan error{"headed-one": make(chan error, 1), "headed-two": make(chan error, 1)}
		d := New([]accounts.Account{{Line: 1, Token: "headed-one"}, {Line: 2, Token: "headed-two"}})
		launch := pageLaunch(triggers)
		d.start(ctx, 0, launch)
		d.start(ctx, 1, launch)
		synctest.Wait()
		triggers["headed-one"] <- errSignedOut
		triggers["headed-two"] <- errChallenge
		synctest.Wait()
		d.stop(1) // the person stops this row themselves
		synctest.Wait()
		cancel() // quit
		d.sessions.Wait()
		rows := d.snapshot()
		if rows[0].state != browser.StateSignedOut || !browser.FailedState(rows[0].state) || rows[1].state != "Stopped" {
			t.Fatal(rows)
		}
	})
}

func TestFailedCountSignedOut(t *testing.T) {
	rows := []accountState{{state: "Running"}, {state: "Failed"}, {state: "Load error"}, {state: browser.StateSignedOut}, {state: browser.StateChallenge}, {state: "Stopped"}}
	frame := renderDashboard(rows, measurements{}, 0, 80, 24, "")
	if !strings.Contains(frame, "4 failed") {
		t.Fatal(frame)
	}
}

// tokenSet records tokens seen by lookup and launch goroutines.
type tokenSet struct {
	mu   sync.Mutex
	seen []string
}

func (s *tokenSet) add(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, token)
}

func (s *tokenSet) has(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.seen, token)
}

func TestExpiredPicker(t *testing.T) {
	dir := t.TempDir()
	saveFixture(t, dir, "a.token", "expired-one")
	saveFixture(t, dir, "b.token", "busy-two")
	saveFixture(t, dir, "c.token", "fresh-three")
	saveFixture(t, dir, "team.tokens", "c.token\na.token")
	saveFixture(t, dir, "other.tokens", "sub/d.token")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	saveFixture(t, dir, "sub/d.token", "expired-four")
	cache := newUsernameCache(t.Context())
	var looked tokenSet
	cache.lookup = func(_ context.Context, token string) (string, error) {
		looked.add(token)
		switch {
		case strings.HasPrefix(token, "expired"):
			return "", errors.New("HTTP 401")
		case token == "busy-two":
			return "", errors.New("HTTP 429")
		}
		return "Carol", nil
	}
	p := filePicker{cache: cache}
	p.open(dir)
	for range 3 {
		select {
		case r := <-p.results:
			p.names[r.index] = r.name
		case <-time.After(2 * time.Second):
			t.Fatal("missing lookup")
		}
	}
	frame := p.view(80, 16)
	for _, want := range []string{
		fmt.Sprintf("\033[38;5;%d;48;5;%dm%-22s", coral, highlight, "Expired"),
		fmt.Sprintf("\033[38;5;%d;48;5;%dm%-22s", gold, base, "HTTP 429"),
		"Carol",
	} {
		if !strings.Contains(frame, want) {
			t.Fatalf("missing %q in %s", want, frame)
		}
	}
	if strings.Contains(frame, "expired-") || looked.has("expired-four") {
		t.Fatal("unexpected credential display or group lookup")
	}

	d := New(nil)
	d.names = cache
	var launched tokenSet
	launch := func(_ context.Context, token string, _ browser.Session, ready func()) error {
		launched.add(token)
		return nil
	}
	ctx := t.Context()
	if _, started, err := d.spawn(ctx, filepath.Join(dir, "a.token"), launch); !errors.Is(err, resolve.ErrExpired) || started != 0 || strings.Contains(err.Error(), "expired-") {
		t.Fatal(started, err)
	}
	if _, started, err := d.spawn(ctx, filepath.Join(dir, "team.tokens"), launch); err == nil || err.Error() != "skipped 1 expired: a.token" || started != 1 {
		t.Fatal("group does not skip only the expired member", started, err)
	}
	for _, file := range []string{"b.token", "other.tokens"} {
		if _, started, err := d.spawn(ctx, filepath.Join(dir, file), launch); err != nil || started != 1 {
			t.Fatal(file, started, err)
		}
	}
	d.sessions.Wait()
	if launched.has("expired-one") || !launched.has("fresh-three") || !launched.has("busy-two") || !launched.has("expired-four") {
		t.Fatal(launched.seen)
	}
	if len(d.rows) != 3 {
		t.Fatalf("refused launches added rows: %d", len(d.rows))
	}
}

// An expired group member is skipped; the rest of the group launches.
func TestGroupSkipsExpired(t *testing.T) {
	dir := t.TempDir()
	saveFixture(t, dir, "alice.token", "fresh-one")
	saveFixture(t, dir, "bob.token", "expired-two")
	saveFixture(t, dir, "carol.token", "expired-three")
	saveFixture(t, dir, "team.tokens", "alice.token\nbob.token")
	saveFixture(t, dir, "gone.tokens", "bob.token\ncarol.token")
	cache := newUsernameCache(t.Context())
	cache.lookup = func(_ context.Context, token string) (string, error) {
		if strings.HasPrefix(token, "expired") {
			return "", errors.New("HTTP 401")
		}
		return "Alice", nil
	}
	for _, token := range []string{"fresh-one", "expired-two", "expired-three"} {
		cache.resolve(token)
	}
	d := New(nil)
	d.names = cache
	var launched tokenSet
	launch := func(_ context.Context, token string, _ browser.Session, ready func()) error {
		launched.add(token)
		return nil
	}
	ctx := t.Context()
	first, started, err := d.spawn(ctx, filepath.Join(dir, "team.tokens"), launch)
	if err == nil || err.Error() != "skipped 1 expired: bob.token" || started != 1 || first != 0 {
		t.Fatal(first, started, err)
	}
	_, started, err = d.spawn(ctx, filepath.Join(dir, "gone.tokens"), launch)
	if err == nil || err.Error() != "skipped 2 expired: bob.token, carol.token" || started != 0 {
		t.Fatal(started, err)
	}
	_, started, err = d.spawn(ctx, filepath.Join(dir, "bob.token"), launch)
	if !errors.Is(err, resolve.ErrExpired) || started != 0 {
		t.Fatal(started, err)
	}
	d.sessions.Wait()
	if !launched.has("fresh-one") || launched.has("expired-two") || launched.has("expired-three") || len(d.rows) != 1 {
		t.Fatal(launched.seen, len(d.rows))
	}
}

func TestLiveStatesDashboard(t *testing.T) {
	styles := map[string]bool{}
	for _, state := range []string{"Running", browser.StateInGame, browser.StateNotInGame, browser.StateSignedOut, "Loading"} {
		color, icon := statusStyle(state)
		styles[fmt.Sprint(color, icon)] = true
	}
	if len(styles) != 5 {
		t.Fatal("new states share a style with Running or the default")
	}
	if a, b := fmt.Sprint(statusStyle(browser.StateSignedOut)), fmt.Sprint(statusStyle(browser.StateChallenge)); a != b {
		t.Fatal(a, b)
	}

	synctest.Test(t, func(t *testing.T) {
		d := New([]accounts.Account{{Line: 1}, {Line: 2}, {Line: 3}, {Line: 4}})
		for i, row := range d.rows {
			row.Status("Running", nil)
			row.ScheduleClick(time.Now().Add(15 * time.Minute)) // the browser keep-alive interval
			switch i {
			case 1:
				row.Presence(browser.StateInGame)
			case 2:
				row.Presence(browser.StateNotInGame)
			case 3:
				row.Status(browser.StateSignedOut, nil)
			}
		}
		rows := d.snapshot()
		for i, r := range rows {
			if (r.clickIn == 15*time.Minute) != (i < 3) {
				t.Fatal(i, r)
			}
		}
		for _, width := range []int{56, 80} {
			frame := renderDashboard(rows, measurements{}, 0, width, 16, "")
			// Running and presence's In game both read "In-game".
			for _, want := range []string{"3/4 running", "In-game", browser.StateNotInGame, browser.StateSignedOut} {
				if !strings.Contains(frame, want) {
					t.Fatalf("missing %q in %s", want, frame)
				}
			}
			if strings.Count(frame, "15:00") != 3 {
				t.Fatal(frame)
			}
		}
	})

	var rows []accountState
	for _, state := range []string{"Running", browser.StateInGame, browser.StateNotInGame, browser.StateSignedOut, "Loading"} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		rows = append(rows, accountState{state: state, ctx: ctx})
	}
	m := measure(t.Context(), rows, measurements{})
	for _, r := range rows {
		if _, sampled := m.pages[r.ctx]; sampled != browser.LiveState(r.state) {
			t.Fatalf("%s: page sampled %v", r.state, sampled)
		}
	}
}

// A signed-out or challenge row without a place reads like a stopped one.
func TestSignedOutHeader(t *testing.T) {
	for _, state := range []string{browser.StateSignedOut, browser.StateChallenge, "Failed", "Stopped"} {
		frame := renderDashboard([]accountState{{line: 1, state: state}}, measurements{}, 0, 80, 24, "")
		if !strings.Contains(frame, "No active place") || strings.Contains(frame, "Resolving place") {
			t.Fatalf("%s: %s", state, frame)
		}
	}
}

// A running action stops when the page lands on sign-in or challenge or the
// tab crashes.
func TestPageEndCancelsAction(t *testing.T) {
	for _, state := range []string{browser.StateSignedOut, browser.StateChallenge, "Failed"} {
		d := New([]accounts.Account{{Line: 1}})
		d.rows[0].Status("Running", nil)
		action, cancel := context.WithCancel(t.Context())
		defer cancel()
		d.rows[0].actionCancel = cancel
		d.rows[0].End(state, "page ended", nil)
		if action.Err() == nil {
			t.Fatalf("%s: action still runs", state)
		}
	}
}

// Run with BROCLI_TEST_CHROME set to the browser executable. The dashboard's
// own start path and row run the real browser session, built the way
// cmd/brocli's newLauncher builds it after resolving the link (that launcher
// lives in package main and cannot be imported here). A local server stands in
// for play.roblox.com, which sends the page to the www.roblox.com sign-in
// route. Chrome resolves every other roblox.com host to nothing and Go's HTTP
// transport is replaced, so no request leaves the machine.
func TestSignedOutDashboardBrowser(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	var mu sync.Mutex
	served := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		served[r.Host+r.URL.Path]++
		mu.Unlock()
		if r.Host == "play.roblox.com" {
			http.Redirect(w, r, "http://www.roblox.com/login", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<!doctype html><title>Sign in</title><p>Sign in"))
	}))
	defer server.Close()
	var goRequests atomic.Int32
	saved := http.DefaultTransport
	defer func() { http.DefaultTransport = saved }()
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		goRequests.Add(1)
		return nil, errors.New("blocked in tests")
	})

	parent, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	addr := server.Listener.Addr().String()
	rules := "MAP play.roblox.com " + addr + ", MAP www.roblox.com " + addr + ", MAP * ~NOTFOUND"
	base := append(browser.LowPowerOptions(browser.BaseOptions(false)), chromedp.ExecPath(path),
		chromedp.Flag("host-resolver-rules", rules), chromedp.Flag("no-proxy-server", true))
	pool := &browser.Pool{Quiet: true}
	const link = "http://play.roblox.com/games/start?placeId=1"
	launch := func(ctx context.Context, token string, s browser.Session, ready func()) error {
		s.Progress().SetPlace("1", "")
		return s.WithGPUFallback(ctx, false, "swiftshader", func(mode string) error {
			s.Progress().Status("Starting", nil)
			window, closeWindow, err := pool.Open(parent, ctx, mode, browser.GraphicsOptions(base, false, mode), true)
			if err != nil {
				return err
			}
			defer closeWindow()
			s.Progress().Status("Loading", window)
			return s.Run(ctx, window, token, "1", link, browser.RunOptions{LowPower: true, AllowSoftware: true}, ready, &pool.Stats)
		})
	}

	d := New([]accounts.Account{{Line: 1, Token: "test-token"}})
	if !d.start(parent, 0, launch) {
		t.Fatal("start refused")
	}
	row := d.rows[0]
	ended := func() bool {
		row.mu.Lock()
		defer row.mu.Unlock()
		return row.ended
	}
	for !ended() {
		if parent.Err() != nil {
			t.Fatal("headless session did not end on the sign-in page:", rowState(row))
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Presence polls start at once on a running page; give any a chance.
	time.Sleep(2 * time.Second)
	cancel()
	d.sessions.Wait()
	states := d.snapshot()
	if states[0].state != browser.StateSignedOut || states[0].failure != errSignedOut.Error() {
		t.Fatal(states[0].state, states[0].failure)
	}
	failed := 0
	for _, r := range states {
		if browser.FailedState(r.state) {
			failed++
		}
	}
	if failed != 1 {
		t.Fatal("signed out row not counted as failed at exit")
	}
	row.mu.Lock()
	nextClick := row.nextClick
	row.mu.Unlock()
	if !nextClick.IsZero() || states[0].clickIn != 0 {
		t.Fatal("anti-idle clicks were scheduled for a signed-out session")
	}
	mu.Lock()
	defer mu.Unlock()
	if served["play.roblox.com/games/start"] != 1 || served["www.roblox.com/login"] != 1 || goRequests.Load() != 0 {
		t.Fatalf("served %v, %d requests from brocli's Roblox client", served, goRequests.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
