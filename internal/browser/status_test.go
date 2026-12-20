package browser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/chromedp"

	"roblox-cli/resolve"
)

// stateRecorder keeps a session's state the way a dashboard row does for the
// page watcher and presence polls.
type stateRecorder struct {
	nopReporter
	mu             sync.Mutex
	state, failure string
	next           time.Time
}

func (r *stateRecorder) Status(state string, _ context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = state
}

func (r *stateRecorder) End(state, reason string, _ context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failure == "" {
		r.failure = reason
	}
	r.state = state
}

func (r *stateRecorder) Presence(state string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if LiveState(r.state) {
		r.state = state
	}
}

func (r *stateRecorder) ScheduleClick(next time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next = next
}

func (r *stateRecorder) get() (state, failure string, next time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state, r.failure, r.next
}

func rowState(r *stateRecorder) string {
	state, _, _ := r.get()
	return state
}

func TestLiveStates(t *testing.T) {
	for _, state := range []string{"Running", StateInGame, StateNotInGame} {
		if !LiveState(state) || FailedState(state) {
			t.Fatal(state)
		}
	}
	for _, state := range []string{"Failed", StateSignedOut, StateChallenge} {
		if LiveState(state) || !FailedState(state) {
			t.Fatal(state)
		}
	}
	for _, state := range []string{"Queued", "Loading", "Load error", "Stopped", "Stopping"} {
		if LiveState(state) || FailedState(state) {
			t.Fatal(state)
		}
	}
}

func TestRouteState(t *testing.T) {
	for raw, want := range map[string]string{
		"https://www.roblox.com/login?ReturnUrl=%2Fgames%2F1":  StateSignedOut,
		"https://www.roblox.com/login":                         StateSignedOut,
		"https://roblox.com/login":                             StateSignedOut,
		"https://www.roblox.com/challenge/captcha?token=x":     StateChallenge,
		"https://play.roblox.com/games/start?placeId=1":        "",
		"https://www.roblox.com/home":                          "",
		"https://www.roblox.com/games/1/login-simulator":       "",
		"https://login.roblox.com/":                            "",
		"https://example.org/login":                            "",
		"https://notroblox.com/challenge":                      "",
		"https://users.roblox.com/v1/users/authenticated":      "",
		"https://www.roblox.com/request-error?code=challenged": "",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := routeState(u); got != want {
			t.Errorf("%s: got %q, want %q", raw, got, want)
		}
	}
}

// Only the first path segment, after one optional locale, names the route.
func TestRouteFirstSegment(t *testing.T) {
	for raw, want := range map[string]string{
		"https://www.roblox.com/Login":                      StateSignedOut,
		"https://www.roblox.com/LOGIN?ReturnUrl=%2Fhome":    StateSignedOut,
		"https://www.roblox.com/de/login":                   StateSignedOut,
		"https://www.roblox.com/en-us/Login":                StateSignedOut,
		"https://www.roblox.com/pt-BR/challenge/captcha":    StateChallenge,
		"https://www.roblox.com/Challenge":                  StateChallenge,
		"https://www.roblox.com/games/123/challenge":        "",
		"https://www.roblox.com/games/123/login":            "",
		"https://www.roblox.com/users/1/profile/login":      "",
		"https://www.roblox.com/de/en/login":                "",
		"https://www.roblox.com/eng/login":                  "",
		"https://www.roblox.com/e1/login":                   "",
		"https://www.roblox.com/de":                         "",
		"https://www.roblox.com/":                           "",
		"https://www.roblox.com/discover#/sortName/login":   "",
		"https://www.roblox.com/home?next=%2Flogin":         "",
		"https://www.roblox.com/catalog/login/challenge/de": "",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := routeState(u); got != want {
			t.Errorf("%s: got %q, want %q", raw, got, want)
		}
	}
}

type presencePoll struct {
	inGame bool
	retry  time.Duration
	err    error
}

// pollLog records when each poll came, relative to load.
type pollLog struct {
	mu sync.Mutex
	at []time.Duration
}

func (l *pollLog) times() []time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.at)
}

// fakePresence answers polls from script in order. Once the script is used up
// every poll fails.
func fakePresence(t *testing.T, script []presencePoll, record *pollLog) presenceFunc {
	start := time.Now()
	return func(ctx context.Context, token string, userID int64) (bool, time.Duration, error) {
		if token != "private-one" || userID != 42 {
			t.Errorf("poll used token %q and user %d", token, userID)
		}
		record.mu.Lock()
		defer record.mu.Unlock()
		record.at = append(record.at, time.Since(start))
		if len(record.at) > len(script) {
			return false, 0, errors.New("HTTP 500")
		}
		p := script[len(record.at)-1]
		return p.inGame, p.retry, p.err
	}
}

var limited = fmt.Errorf("presence: %w", errRateLimited)

func TestPresenceStates(t *testing.T) {
	notIn, in, failed := presencePoll{}, presencePoll{inGame: true}, presencePoll{err: errors.New("HTTP 500")}
	for _, tc := range []struct {
		name       string
		lookupFail int // user ID lookups that fail before one succeeds
		script     []presencePoll
		at         []time.Duration // seconds after load
		want       []string        // row state after each poll
	}{
		{
			name:   "three minutes then two misses",
			script: []presencePoll{notIn, notIn, notIn, notIn, in, notIn, {err: limited}, notIn, failed, in},
			at:     []time.Duration{0, 60, 120, 180, 240, 300, 360, 480, 540, 600},
			want:   []string{"Running", "Running", "Running", StateNotInGame, StateInGame, StateInGame, StateInGame, StateNotInGame, StateNotInGame, StateInGame},
		},
		{
			name:       "failed polls count toward neither rule",
			lookupFail: 1,
			script:     []presencePoll{notIn, failed, notIn, in, notIn, in, notIn, failed, notIn},
			at:         []time.Duration{120, 180, 240, 300, 360, 420, 480, 540, 600},
			want:       []string{"Running", "Running", StateNotInGame, StateInGame, StateInGame, StateInGame, StateInGame, StateInGame, StateNotInGame},
		},
		{
			name:   "in game at once",
			script: []presencePoll{in, in, notIn, in},
			at:     []time.Duration{0, 60, 120, 180},
			want:   []string{StateInGame, StateInGame, StateInGame, StateInGame},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				row := &stateRecorder{}
				row.Status("Running", nil)
				var lookups atomic.Int32
				userID := func(_ context.Context, token string) (int64, error) {
					if token != "private-one" {
						t.Errorf("lookup used token %q", token)
					}
					if int(lookups.Add(1)) <= tc.lookupFail {
						return 0, errors.New("HTTP 500")
					}
					return 42, nil
				}
				var record pollLog
				start := time.Now()
				go watchPresence(ctx, row, "private-one", userID, fakePresence(t, tc.script, &record))
				for i, want := range tc.at {
					time.Sleep(start.Add(want * time.Second).Sub(time.Now()))
					synctest.Wait()
					at := record.times()
					if len(at) != i+1 || at[i] != want*time.Second {
						t.Fatalf("poll %d: polls at %v", i, at)
					}
					if state := rowState(row); state != tc.want[i] {
						t.Fatalf("after poll %d at %v: got %q, want %q", i, at[i], state, tc.want[i])
					}
				}
				cancel()
				synctest.Wait()
				polls := len(record.times())
				time.Sleep(time.Hour)
				if len(record.times()) != polls || int(lookups.Load()) != tc.lookupFail+1 {
					t.Fatalf("polled after the session ended: %v, %d lookups", record.times(), lookups.Load())
				}
			})
		})
	}
}

func TestPresenceBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		row := &stateRecorder{}
		row.Status("Running", nil)
		ok := presencePoll{inGame: true}
		script := []presencePoll{
			{err: limited}, {err: limited}, {err: limited}, {err: limited}, {err: limited},
			ok, {err: errors.New("HTTP 500")},
			{retry: 15 * time.Minute, err: limited}, {retry: 30 * time.Second, err: limited},
			ok, ok,
		}
		var record pollLog
		userID := func(context.Context, string) (int64, error) { return 42, nil }
		go watchPresence(ctx, row, "private-one", userID, fakePresence(t, script, &record))
		time.Sleep(3360*time.Second + time.Millisecond)
		synctest.Wait()
		cancel()
		var seconds []int
		for _, d := range record.times() {
			seconds = append(seconds, int(d/time.Second))
		}
		want := []int{0, 120, 360, 840, 1440, 2040, 2100, 2160, 3060, 3300, 3360}
		if fmt.Sprint(seconds) != fmt.Sprint(want) {
			t.Fatalf("polls at %v, want %v", seconds, want)
		}
		if state := rowState(row); state != StateInGame {
			t.Fatal(state)
		}
	})
}

// A failed user-ID lookup backs off like a rate-limited poll, and success
// returns polls to one a minute.
func TestUserIDLookupBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		row := &stateRecorder{}
		row.Status("Running", nil)
		start := time.Now()
		var lookups []int
		userID := func(context.Context, string) (int64, error) {
			lookups = append(lookups, int(time.Since(start)/time.Second))
			if len(lookups) <= 5 {
				return 0, errors.New("HTTP 500")
			}
			return 42, nil
		}
		var record pollLog
		go watchPresence(ctx, row, "private-one", userID, fakePresence(t, []presencePoll{{inGame: true}, {inGame: true}}, &record))
		time.Sleep(2100*time.Second + time.Millisecond)
		synctest.Wait()
		cancel()
		synctest.Wait()
		var polls []int
		for _, d := range record.times() {
			polls = append(polls, int(d/time.Second))
		}
		if fmt.Sprint(lookups) != fmt.Sprint([]int{0, 120, 360, 840, 1440, 2040}) || fmt.Sprint(polls) != fmt.Sprint([]int{2040, 2100}) {
			t.Fatalf("lookups at %v, polls at %v", lookups, polls)
		}
	})
}

// A rate-limited user-ID lookup waits out Retry-After when it is longer than
// the backoff.
func TestUserIDLookupRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		row := &stateRecorder{}
		row.Status("Running", nil)
		start := time.Now()
		var lookups []int
		userID := func(context.Context, string) (int64, error) {
			lookups = append(lookups, int(time.Since(start)/time.Second))
			if len(lookups) == 1 {
				return 0, fmt.Errorf("lookup: %w", &resolve.RateLimitError{RetryAfter: 15 * time.Minute})
			}
			return 42, nil
		}
		var record pollLog
		go watchPresence(ctx, row, "private-one", userID, fakePresence(t, []presencePoll{{inGame: true}}, &record))
		time.Sleep(900*time.Second + time.Millisecond)
		synctest.Wait()
		cancel()
		synctest.Wait()
		if fmt.Sprint(lookups) != fmt.Sprint([]int{0, 900}) || len(record.times()) != 1 {
			t.Fatalf("lookups at %v, polls at %v", lookups, record.times())
		}
	})
}

// A session in the style of Run: the page watcher ends the in-use work under
// active, and waitPage decides whether the session ends.
func watchedLaunch(triggers map[string]chan error, clicks, polls *atomic.Int32) LaunchFunc {
	return func(ctx context.Context, token string, s Session, ready func()) error {
		active, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		s.Progress().Status("Running", nil)
		ready()
		go keepGameActive(active, s.Progress(), func(context.Context) { clicks.Add(1) })
		userID := func(context.Context, string) (int64, error) { return 42, nil }
		check := func(context.Context, string, int64) (bool, time.Duration, error) {
			polls.Add(1)
			return true, 0, nil
		}
		go watchPresence(active, s.Progress(), token, userID, check)
		select {
		case reason := <-triggers[token]:
			s.endPage(nil, stop, reason)
		case <-ctx.Done():
		}
		return s.waitPage(ctx, active, strings.HasPrefix(token, "headed"))
	}
}

// Sign-in, challenge and crash stop a session's clicks and presence polls. A
// headless session ends, a visible window stays open until it is closed, and
// a crashed tab ends either kind.
func TestPageEndStopsWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		tokens := []string{"headless-one", "headed-two", "headless-three", "headed-four"}
		triggers := map[string]chan error{}
		rows := map[string]*stateRecorder{}
		results := map[string]chan error{}
		var clicks, polls atomic.Int32
		launch := watchedLaunch(triggers, &clicks, &polls)
		starting := make(chan struct{}, len(tokens))
		for _, token := range tokens {
			triggers[token] = make(chan error, 1)
			rows[token] = &stateRecorder{}
			results[token] = make(chan error, 1)
		}
		for _, token := range tokens {
			go func() {
				results[token] <- LaunchOne(ctx, starting, token, Quiet(rows[token]), launch)
			}()
		}
		synctest.Wait()
		for token, row := range rows {
			if state := rowState(row); state != StateInGame {
				t.Fatal(token, state)
			}
		}
		if polls.Load() != 4 {
			t.Fatal(polls.Load())
		}
		triggers["headless-one"] <- errSignedOut
		triggers["headed-two"] <- errChallenge
		triggers["headed-four"] <- errTabCrashed
		synctest.Wait()
		for token, want := range map[string][2]string{
			"headless-one":   {StateSignedOut, errSignedOut.Error()},
			"headed-two":     {StateChallenge, errChallenge.Error()},
			"headless-three": {StateInGame, ""},
			"headed-four":    {"Failed", "Tab crashed"},
		} {
			if state, failure, _ := rows[token].get(); state != want[0] || failure != want[1] {
				t.Fatal(token, state, failure)
			}
		}
		for token, want := range map[string]error{"headless-one": errSignedOut, "headed-four": errTabCrashed} {
			if err := <-results[token]; !errors.Is(err, want) {
				t.Fatal(token, err)
			}
		}
		if len(results["headed-two"]) != 0 {
			t.Fatal("visible window closed on a challenge page")
		}
		polls.Store(0)
		time.Sleep(keepaliveInterval + time.Minute)
		synctest.Wait()
		// Only the third account clicks and polls.
		if clicks.Load() != 1 || polls.Load() != 16 {
			t.Fatalf("%d clicks, %d polls", clicks.Load(), polls.Load())
		}
		cancel()
		if err := <-results["headed-two"]; !errors.Is(err, errChallenge) {
			t.Fatal("challenge window not failed after quit:", err)
		}
		if err := <-results["headless-three"]; err != nil {
			t.Fatal(err)
		}
	})
}

// A --no-tui --headed window that hit sign-in counts as failed after Ctrl+C.
func TestSignedOutPlainQuit(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	for _, reason := range []error{errSignedOut, errChallenge, nil} {
		ctx, cancel := context.WithCancel(t.Context())
		launch := func(ctx context.Context, _ string, s Session, ready func()) error {
			ready()
			active, stop := context.WithCancelCause(ctx)
			defer stop(nil)
			if reason != nil {
				s.endPage(nil, stop, reason)
			}
			cancel() // Ctrl+C while the window waits for sign-in
			return s.waitPage(ctx, active, true)
		}
		err := LaunchOne(ctx, make(chan struct{}, 2), "headed-one", Session{Out: logger, Err: logger}, launch)
		if (reason == nil && err != nil) || (reason != nil && !errors.Is(err, reason)) {
			t.Fatal(reason, err)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// One session's presence polls share one resolver, so after the first poll
// fetched the CSRF token each poll is a single request.
func TestPresencePollOneRequest(t *testing.T) {
	var methods []string
	saved := http.DefaultTransport
	defer func() { http.DefaultTransport = saved }()
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		methods = append(methods, req.Method+" "+req.URL.Host)
		if req.Header.Get("X-CSRF-Token") != "kept" {
			return &http.Response{StatusCode: 403, Header: http.Header{"X-Csrf-Token": {"kept"}}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"userPresences":[{"userId":42,"userPresenceType":2}]}`))}, nil
	})
	check := robloxPresence("private-one")
	for range 3 {
		if inGame, _, err := check(t.Context(), "private-one", 42); !inGame || err != nil {
			t.Fatal(inGame, err)
		}
	}
	if len(methods) != 4 {
		t.Fatalf("%d requests for 3 polls: %v", len(methods), methods)
	}
}

// Run with BROCLI_TEST_CHROME set to the browser executable. The real Run
// loads a sign-in page that a local server serves as www.roblox.com. Chrome
// resolves every other roblox.com host to nothing and Go's HTTP transport,
// which brocli's Roblox requests use, is replaced, so no request leaves the
// machine.
func TestSignedOutBrowser(t *testing.T) {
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
	rules := "MAP www.roblox.com " + server.Listener.Addr().String() + ", MAP * ~NOTFOUND"
	opts := append(GraphicsOptions(LowPowerOptions(BaseOptions(false)), false, "swiftshader"),
		chromedp.ExecPath(path), chromedp.Flag("host-resolver-rules", rules), chromedp.Flag("no-proxy-server", true))
	var pool Pool
	session, closeSession, err := pool.Open(parent, parent, "swiftshader", opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession()
	row := &stateRecorder{}
	logger := log.New(io.Discard, "", 0)
	s := Session{Out: logger, Err: logger, Report: row}
	row.Status("Loading", session)
	done := make(chan error, 1)
	go func() {
		done <- s.Run(parent, session, "test-token", "1", "http://www.roblox.com/login", RunOptions{LowPower: true, AllowSoftware: true}, func() {}, &pool.Stats)
	}()
	select {
	case err = <-done:
	case <-time.After(45 * time.Second):
		t.Fatal("headless session did not end on the sign-in page")
	}
	if !errors.Is(err, errSignedOut) {
		t.Fatal(err)
	}
	state, failure, nextClick := row.get()
	if state != StateSignedOut || failure != errSignedOut.Error() || !FailedState(state) {
		t.Fatal(state, failure)
	}
	if !nextClick.IsZero() {
		t.Fatal("anti-idle clicks were scheduled for a signed-out session")
	}
	mu.Lock()
	defer mu.Unlock()
	if served["www.roblox.com/login"] != 1 || goRequests.Load() != 0 {
		t.Fatalf("served %v, %d requests from brocli's Roblox client", served, goRequests.Load())
	}
}

// Run with BROCLI_TEST_CHROME set to the browser executable. No account data
// or external site is used.
func TestTabCrashBrowser(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	parent, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	opts := append(GraphicsOptions(LowPowerOptions(BaseOptions(false)), false, "swiftshader"), chromedp.ExecPath(path))
	var pool Pool
	var windows []context.Context
	for range 2 {
		ctx, closeWindow, err := pool.Open(parent, parent, "swiftshader", opts, true)
		if err != nil {
			t.Fatal(err)
		}
		defer closeWindow()
		windows = append(windows, ctx)
	}
	row := &stateRecorder{}
	logger := log.New(io.Discard, "", 0)
	s := Session{Out: logger, Err: logger, Report: row}
	row.Status("Running", windows[0])
	active := s.watchPage(windows[0])
	crash, stop := context.WithTimeout(windows[0], 5*time.Second)
	chromedp.Run(crash, chromedp.Navigate("chrome://crash")) // The tab dies before the load completes.
	stop()
	select {
	case <-active.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("tab crash not detected")
	}
	if err := s.waitPage(parent, active, true); !errors.Is(err, errTabCrashed) {
		t.Fatal(err)
	}
	if state, failure, _ := row.get(); state != "Failed" || failure != "Tab crashed" {
		t.Fatal(state, failure)
	}
	// Chrome and the sibling window stay alive.
	if v, err := chromedp.Run(windows[1], chromedp.Evaluate[int]("1+1")); err != nil || v != 2 {
		t.Fatal(v, err)
	}
	if pool.Stats.browsers.Load() != 1 {
		t.Fatal("browser process count changed")
	}
}
