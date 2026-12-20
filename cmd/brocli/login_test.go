package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"roblox-cli/internal/accounts"
)

func TestLoginArgs(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		want  loginArgs
		error bool
	}{
		{args: []string{"alice"}, want: loginArgs{name: "alice"}},
		{args: []string{"alice.token"}, want: loginArgs{name: "alice"}},
		{args: []string{"--dir", "/tmp/x", "--force", "bob"}, want: loginArgs{dir: "/tmp/x", force: true, name: "bob"}},
		{args: []string{"--force", "--dir=/d", "bob.token"}, want: loginArgs{dir: "/d", force: true, name: "bob"}},
		{args: []string{}, error: true},
		{args: []string{"--force"}, error: true},
		{args: []string{"alice", "bob"}, error: true},
		{args: []string{"alice", "--force"}, error: true}, // the name comes last
		{args: []string{"a/b"}, error: true},
		{args: []string{"../alice"}, error: true},
		{args: []string{`a\b`}, error: true},
		{args: []string{""}, error: true},
		{args: []string{".token"}, error: true},
		{args: []string{"--nope", "alice"}, error: true},
	} {
		got, err := parseLoginArgs(tc.args)
		if tc.error {
			if err == nil {
				t.Errorf("%q: expected an error, got %+v", tc.args, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%q: got %+v, %v; want %+v", tc.args, got, err, tc.want)
		}
	}
}

func TestLoginNeedsDisplay(t *testing.T) {
	none := func(string) string { return "" }
	if err := checkLoginDisplay("linux", none); err == nil || !strings.Contains(err.Error(), "display") {
		t.Errorf("linux without a display: %v", err)
	}
	for _, name := range []string{"DISPLAY", "WAYLAND_DISPLAY"} {
		env := func(k string) string {
			if k == name {
				return ":1"
			}
			return ""
		}
		if err := checkLoginDisplay("linux", env); err != nil {
			t.Errorf("linux with %s: %v", name, err)
		}
	}
	if err := checkLoginDisplay("darwin", none); err != nil {
		t.Errorf("darwin: %v", err)
	}
	if runtime.GOOS != "linux" {
		return
	}
	// The real entry point fails before any browser starts.
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	dir := t.TempDir()
	err := runLogin(context.Background(), []string{"--dir", dir, "alice"})
	if err == nil || !strings.Contains(err.Error(), "requires a display") {
		t.Fatalf("expected a display error, got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("folder changed: %v", entries)
	}
}

func TestSaveToken(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config", "brocli")
	path, err := saveToken(dir, "alice", "secret-value", false)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "alice.token") {
		t.Errorf("path %s", path)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
		t.Errorf("folder mode: %v %v", info.Mode(), err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("file mode: %v %v", info.Mode(), err)
	}
	if data, _ := os.ReadFile(path); string(data) != "secret-value\n" {
		t.Errorf("content %q", data)
	}
	list, err := accounts.Load(path)
	if err != nil || len(list) != 1 || list[0].Token != "secret-value" || list[0].Source != path {
		t.Errorf("loader: %+v %v", list, err)
	}

	// Refuse to overwrite without --force, both before Chrome and at save time.
	if err := checkTokenFree(path, false); err == nil || strings.Contains(err.Error(), "secret-value") {
		t.Errorf("checkTokenFree: %v", err)
	}
	if err := checkTokenFree(path, true); err != nil {
		t.Errorf("checkTokenFree with force: %v", err)
	}
	if err := checkTokenFree(filepath.Join(dir, "bob.token"), false); err != nil {
		t.Errorf("checkTokenFree on a new name: %v", err)
	}
	if _, err := saveToken(dir, "alice", "other", false); err == nil {
		t.Error("overwrote without --force")
	}
	if data, _ := os.ReadFile(path); string(data) != "secret-value\n" {
		t.Errorf("content changed: %q", data)
	}

	// --force replaces a 0644 file and ends at 0600.
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := saveToken(dir, "alice", "new-value", true); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("file mode after --force: %v %v", info.Mode(), err)
	}
	list, err = accounts.Load(path)
	if err != nil || len(list) != 1 || list[0].Token != "new-value" {
		t.Errorf("loader after --force: %+v %v", list, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("temporary files left: %v", entries)
	}

	// A value the launcher would reject is not saved, and is not echoed.
	if _, err := saveToken(dir, "carol", "bad value", false); err == nil || strings.Contains(err.Error(), "bad value") {
		t.Errorf("invalid value: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "carol.token")); err == nil {
		t.Error("invalid value was saved")
	}
}

func TestWaitForLogin(t *testing.T) {
	const secret = "SECRET-COOKIE-VALUE"
	var accept atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(".ROBLOSECURITY")
		if r.URL.Path != "/v1/users/authenticated" || err != nil || c.Value != secret || !accept.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"id":7,"name":"alice"}`))
	}))
	defer server.Close()
	target := loginTarget{signIn: server.URL + "/login", cookieDomain: "roblox.com", usersBase: server.URL}

	// Polls 0-1: no cookie. 2-3: a cookie the endpoint rejects with 401, and
	// one for another domain. 4+: a new cookie the endpoint accepts.
	var polls atomic.Int32
	gate := func(context.Context) ([]*network.Cookie, error) {
		n := polls.Add(1) - 1
		accept.Store(n >= 4)
		switch {
		case n < 2:
			return []*network.Cookie{{Name: "other", Value: "x", Domain: ".roblox.com"}}, nil
		case n < 4:
			return []*network.Cookie{
				{Name: ".ROBLOSECURITY", Value: "evil", Domain: "roblox.com.evil.example"},
				{Name: ".ROBLOSECURITY", Value: "STALE-COOKIE-VALUE", Domain: ".roblox.com"},
			}, nil
		default:
			return []*network.Cookie{
				{Name: ".ROBLOSECURITY", Value: "evil", Domain: "notroblox.com"},
				{Name: ".ROBLOSECURITY", Value: secret, Domain: "www.roblox.com"},
			}, nil
		}
	}

	dir := t.TempDir()
	var out bytes.Buffer
	path := filepath.Join(dir, "alice.token")
	err := finishLogin(context.Background(), target, gate, dir, "alice", false, &out, time.Millisecond, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if polls.Load() < 5 {
		t.Errorf("stopped after %d polls; expected to keep waiting through the 401", polls.Load())
	}
	if got, want := out.String(), "Signed in as alice. Saved "+path+"\n"; got != want {
		t.Errorf("output %q, want %q", got, want)
	}
	if strings.Contains(out.String(), secret) {
		t.Error("output contains the cookie")
	}
	if list, err := accounts.Load(path); err != nil || list[0].Token != secret {
		t.Errorf("saved token: %v", err)
	}

	// Cancel while the endpoint keeps answering 401.
	accept.Store(false)
	rejected := func(context.Context) ([]*network.Cookie, error) {
		return []*network.Cookie{{Name: ".ROBLOSECURITY", Value: secret, Domain: "roblox.com"}}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	out.Reset()
	err = finishLogin(ctx, target, rejected, dir, "bob", false, &out, time.Millisecond, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "cancel") || strings.Contains(err.Error(), secret) || out.Len() != 0 {
		t.Errorf("cancel: %v, output %q", err, out.String())
	}

	// Timeout.
	_, _, err = waitForLogin(context.Background(), target, rejected, time.Millisecond, 30*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out") || strings.Contains(err.Error(), secret) {
		t.Errorf("timeout: %v", err)
	}

	// The browser goes away before sign-in.
	closed := func(context.Context) ([]*network.Cookie, error) { return nil, errors.New("context canceled") }
	_, _, err = waitForLogin(context.Background(), target, closed, time.Millisecond, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "browser was closed before sign-in") {
		t.Errorf("closed: %v", err)
	}

	// An existing file without --force fails before anything is saved; the cookie is not echoed.
	accept.Store(true)
	err = finishLogin(context.Background(), target, rejected, dir, "alice", false, &out, time.Millisecond, time.Minute)
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("existing file: %v", err)
	}
}

// Run with BROCLI_TEST_CHROME set to the browser executable and a display
// (for example under xvfb-run). It contacts only a local httptest server.
func TestLoginBrowser(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	if checkLoginDisplay(runtime.GOOS, os.Getenv) != nil {
		t.Skip("needs a display")
	}
	const secret = "browser-test-cookie"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: ".ROBLOSECURITY", Value: secret, Path: "/", HttpOnly: true})
			w.Write([]byte("<html><body>signed in</body></html>"))
		case "/v1/users/authenticated":
			if c, err := r.Cookie(".ROBLOSECURITY"); err != nil || c.Value != secret {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"id":42,"name":"tester"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	target := loginTarget{signIn: server.URL + "/login", cookieDomain: "127.0.0.1", usersBase: server.URL}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var out bytes.Buffer
	err := login(ctx, target, loginArgs{dir: dir, name: "tester"}, &out, chromedp.ExecPath(path))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "tester.token")
	if got, want := out.String(), "Signed in as tester. Saved "+file+"\n"; got != want {
		t.Errorf("output %q, want %q", got, want)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("file mode: %v %v", info, err)
	}
	list, err := accounts.Load(file)
	if err != nil || len(list) != 1 || list[0].Token != secret {
		t.Errorf("loader: %v", err)
	}
}

func TestRunLoginDispatch(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // No browser can start from here.
	err := run(t.Context(), []string{"login"})
	if err == nil || err.Error() != loginUsage {
		t.Fatalf("got %v, want the login usage", err)
	}
}

// A cookie the users endpoint rejected is not checked again; a new value is
// checked at once.
func TestWaitForLoginSkipsRejected(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(".ROBLOSECURITY")
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		asked[c.Value]++
		mu.Unlock()
		if c.Value != "fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"id":7,"name":"alice"}`))
	}))
	defer server.Close()
	target := loginTarget{cookieDomain: "roblox.com", usersBase: server.URL}
	var polls atomic.Int32
	cookies := func(context.Context) ([]*network.Cookie, error) {
		value := "stale"
		if polls.Add(1) > 20 {
			value = "fresh"
		}
		return []*network.Cookie{{Name: ".ROBLOSECURITY", Value: value, Domain: ".roblox.com"}}, nil
	}
	token, _, err := waitForLogin(t.Context(), target, cookies, time.Millisecond, 10*time.Second)
	if err != nil || token != "fresh" {
		t.Fatal(token, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if asked["stale"] != 1 || asked["fresh"] != 1 || polls.Load() != 21 {
		t.Fatalf("asked %v over %d polls", asked, polls.Load())
	}
}

// Without --force, a file that appears after the existence check is never
// overwritten: of many concurrent saves exactly one wins.
func TestSaveTokenNoOverwriteRace(t *testing.T) {
	for round := range 20 {
		dir := t.TempDir()
		var wg sync.WaitGroup
		var saved atomic.Int32
		begin := make(chan struct{})
		for i := range 32 {
			wg.Go(func() {
				<-begin
				if _, err := saveToken(dir, "alice", fmt.Sprintf("value-%d", i), false); err == nil {
					saved.Add(1)
				} else if !strings.Contains(err.Error(), "already exists") {
					t.Error(err)
				}
			})
		}
		close(begin)
		wg.Wait()
		if saved.Load() != 1 {
			t.Fatalf("round %d: %d saves succeeded", round, saved.Load())
		}
		entries, _ := os.ReadDir(dir)
		if len(entries) != 1 {
			t.Fatalf("round %d: left %d files", round, len(entries))
		}
	}
}

// slowServer answers every users request with status and records when each
// came. Each poll offers a new cookie value.
func slowServer(t *testing.T, status func(n int) (int, string)) (loginTarget, cookieSource, func() []time.Duration) {
	var mu sync.Mutex
	var at []time.Duration
	start := time.Now()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		at = append(at, time.Since(start))
		n := len(at)
		mu.Unlock()
		code, retry := status(n)
		if retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		w.WriteHeader(code)
		if code == http.StatusOK {
			w.Write([]byte(`{"id":7,"name":"alice"}`))
		}
	}))
	t.Cleanup(server.Close)
	var polls atomic.Int32
	cookies := func(context.Context) ([]*network.Cookie, error) {
		return []*network.Cookie{{Name: ".ROBLOSECURITY", Value: fmt.Sprintf("value-%d", polls.Add(1)), Domain: ".roblox.com"}}, nil
	}
	times := func() []time.Duration {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(at)
	}
	return loginTarget{cookieDomain: "roblox.com", usersBase: server.URL}, cookies, times
}

// After a failed check that is not a 401 the users endpoint is not asked
// again until a doubling backoff has passed, even for a new cookie value.
func TestWaitForLoginBackoff(t *testing.T) {
	savedBackoff, savedMax := loginBackoff, loginMaxBackoff
	defer func() { loginBackoff, loginMaxBackoff = savedBackoff, savedMax }()
	loginBackoff, loginMaxBackoff = 20*time.Millisecond, 80*time.Millisecond
	target, cookies, times := slowServer(t, func(int) (int, string) { return http.StatusInternalServerError, "" })
	if _, _, err := waitForLogin(t.Context(), target, cookies, time.Millisecond, 600*time.Millisecond); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatal(err)
	}
	at := times()
	if len(at) < 2 || len(at) > 12 {
		t.Fatalf("asked %d times, first at %v", len(at), at[:min(len(at), 12)])
	}
	want := 20 * time.Millisecond
	for i := 1; i < len(at); i++ {
		if gap := at[i] - at[i-1]; gap < want {
			t.Fatalf("request %d came %v after the one before, want at least %v: %v", i, gap, want, at)
		}
		want = min(2*want, 80*time.Millisecond)
	}
}

// A rate limit's Retry-After is waited out when it is longer than the backoff.
func TestWaitForLoginRetryAfter(t *testing.T) {
	target, cookies, times := slowServer(t, func(n int) (int, string) {
		if n == 1 {
			return http.StatusTooManyRequests, "3"
		}
		return http.StatusOK, ""
	})
	token, user, err := waitForLogin(t.Context(), target, cookies, time.Millisecond, 10*time.Second)
	if err != nil || token == "" || user.Name != "alice" {
		t.Fatal(token, user, err)
	}
	if at := times(); len(at) != 2 || at[1]-at[0] < 3*time.Second {
		t.Fatalf("asked at %v", at)
	}
}

// A failed save says why, and never shows the cookie.
func TestSaveTokenFailureCause(t *testing.T) {
	const secret = "SECRET-COOKIE-VALUE"
	dir := t.TempDir()
	// A folder where the token file should be makes the final rename fail.
	if err := os.Mkdir(filepath.Join(dir, "alice.token"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "alice.token", "keep"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := saveToken(dir, "alice", secret, true)
	if err == nil || (!strings.Contains(err.Error(), "file exists") && !strings.Contains(err.Error(), "is a directory")) || strings.Contains(err.Error(), secret) {
		t.Fatalf("got %v", err)
	}
}

// The sign-in window gets no graphics or WebGPU flags.
func TestLoginOptions(t *testing.T) {
	t.Setenv("DISPLAY", ":99") // Satisfy VisibleWindow for the argument-recording stub.
	t.Setenv("BROCLI_UNSAFE_WEBGPU", "")
	dir := t.TempDir()
	stub := filepath.Join(dir, "chromium")
	args := filepath.Join(dir, "args")
	t.Setenv("ARGS_FILE", args)
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_FILE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	alloc, release := chromedp.NewExecAllocator(context.Background(), append(loginOptions(), chromedp.ExecPath(stub))...)
	ctx, cancel := chromedp.NewContext(alloc)
	// The stub exits after recording arguments, before the DevTools handshake.
	launchErr := chromedp.Do(ctx)
	cancel()
	release()
	data, err := os.ReadFile(args)
	if err != nil {
		t.Fatalf("%v (launch: %v)", err, launchErr)
	}
	flags := string(data)
	for _, flag := range []string{"--headless", "--enable-unsafe-webgpu", "--enable-gpu", "--use-angle", "--use-gl", "--use-webgpu-adapter", "--no-sandbox"} {
		if strings.Contains(flags, flag) {
			t.Errorf("sign-in window has %s: %s", flag, flags)
		}
	}
}
