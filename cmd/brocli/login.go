package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/chromedp"

	"roblox-cli/internal/accounts"
	"roblox-cli/resolve"
)

// loginTarget holds the Roblox addresses login uses. Tests point them at httptest.
type loginTarget struct {
	signIn       string // page opened in the browser
	cookieDomain string // .ROBLOSECURITY must be set for this domain or a subdomain
	usersBase    string // base passed to resolve.AuthenticatedUser
}

var robloxLogin = loginTarget{"https://www.roblox.com/login", "roblox.com", resolve.UsersAPI}

const (
	loginUsage    = "usage: brocli login [--dir <folder>] [--force] <name>"
	loginInterval = time.Second
	loginTimeout  = 10 * time.Minute
)

// After a failed check that is not a 401, the users endpoint is not asked
// again for loginBackoff, doubling up to loginMaxBackoff, or for Retry-After
// when that is longer. Tests shorten them.
var loginBackoff, loginMaxBackoff = 2 * time.Second, time.Minute

type loginArgs struct {
	dir   string
	force bool
	name  string
}

// cookieSource returns every cookie the browser holds.
type cookieSource func(context.Context) ([]*network.Cookie, error)

// runLogin implements `brocli login [--dir <folder>] [--force] <name>`.
func runLogin(ctx context.Context, args []string) error {
	a, err := parseLoginArgs(args)
	if err != nil {
		return err
	}
	return login(ctx, robloxLogin, a, os.Stdout)
}

func parseLoginArgs(args []string) (loginArgs, error) {
	flags := flag.NewFlagSet("login", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "folder for the .token file")
	force := flags.Bool("force", false, "replace an existing .token file")
	if err := flags.Parse(args); err != nil || flags.NArg() != 1 {
		return loginArgs{}, errors.New(loginUsage)
	}
	name := strings.TrimSuffix(flags.Arg(0), ".token")
	if name == "" || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, os.PathSeparator) {
		return loginArgs{}, errors.New("login name must be a plain name without a path separator")
	}
	return loginArgs{dir: *dir, force: *force, name: name}, nil
}

func checkLoginDisplay(goos string, getenv func(string) string) error {
	if goos == "linux" && getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("login requires a display. Run from a terminal in your Linux desktop session")
	}
	return nil
}

func checkTokenFree(path string, force bool) error {
	if force {
		return nil
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s already exists. Use --force to replace it", path)
	}
	return nil
}

// loginOptions starts a plain visible window. Signing in needs none of the
// graphics flags a game session gets.
func loginOptions() []chromedp.ExecAllocatorOption {
	return append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("no-sandbox", false), chromedp.VisibleWindow)
}

// login opens a visible browser at target.signIn and saves the account's
// token once sign-in completes. extra is appended to the allocator options.
func login(ctx context.Context, target loginTarget, a loginArgs, out io.Writer, extra ...chromedp.ExecAllocatorOption) error {
	if err := checkLoginDisplay(runtime.GOOS, os.Getenv); err != nil {
		return err
	}
	if a.dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return errors.New("cannot find the home folder. Use --dir")
		}
		a.dir = filepath.Join(home, ".config", "brocli")
	}
	if err := checkTokenFree(filepath.Join(a.dir, a.name+".token"), a.force); err != nil {
		return err
	}
	// No user data folder option: chromedp uses a fresh temporary profile
	// and removes it when the allocator is cancelled.
	opts := append(loginOptions(), extra...)
	alloc, cancelAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer cancelAlloc()
	browser, cancel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer cancel()
	if err := chromedp.Do(browser, chromedp.Navigate(target.signIn)); err != nil {
		if ctx.Err() != nil {
			return errors.New("sign-in cancelled")
		}
		return fmt.Errorf("cannot open the sign-in page in Chrome or Chromium: %w", err)
	}
	cookies := func(context.Context) ([]*network.Cookie, error) {
		res, err := chromedp.CallBrowser(browser, storage.GetCookies, storage.GetCookiesParams{})
		return res.Cookies, err
	}
	return finishLogin(ctx, target, cookies, a.dir, a.name, a.force, out, loginInterval, loginTimeout)
}

// finishLogin waits for sign-in, saves the token and reports the account.
func finishLogin(ctx context.Context, target loginTarget, cookies cookieSource, dir, name string, force bool, out io.Writer, interval, timeout time.Duration) error {
	token, user, err := waitForLogin(ctx, target, cookies, interval, timeout)
	if err != nil {
		return err
	}
	path, err := saveToken(dir, name, token, force)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Signed in as %s. Saved %s\n", user.Name, path)
	return nil
}

// waitForLogin polls cookies until the browser holds a .ROBLOSECURITY cookie
// for target.cookieDomain that the users endpoint accepts. Cookies are read
// every interval; after a failed check that is not a 401 the endpoint waits
// out the backoff whatever the cookie. Errors never contain the cookie value.
func waitForLogin(ctx context.Context, target loginTarget, cookies cookieSource, interval, timeout time.Duration) (string, resolve.User, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	rejected := "" // the last value the users endpoint answered 401 for
	var backoff time.Duration
	var next time.Time // no users request before this
	for {
		list, err := cookies(ctx)
		if ctx.Err() != nil {
			return "", resolve.User{}, errors.New("sign-in cancelled")
		}
		if err != nil {
			return "", resolve.User{}, errors.New("the browser was closed before sign-in")
		}
		for _, c := range list {
			if time.Now().Before(next) {
				break
			}
			if c.Name != ".ROBLOSECURITY" || c.Value == "" || c.Value == rejected || !inDomain(c.Domain, target.cookieDomain) {
				continue
			}
			user, err := resolve.AuthenticatedUser(ctx, target.usersBase, c.Value)
			if err == nil {
				return c.Value, user, nil
			}
			if errors.Is(err, resolve.ErrExpired) {
				rejected = c.Value
				continue
			}
			backoff = min(max(2*backoff, loginBackoff), loginMaxBackoff)
			wait := backoff
			var limited *resolve.RateLimitError
			if errors.As(err, &limited) {
				wait = max(wait, limited.RetryAfter)
			}
			next = time.Now().Add(wait)
		}
		select {
		case <-ctx.Done():
			return "", resolve.User{}, errors.New("sign-in cancelled")
		case <-deadline.C:
			return "", resolve.User{}, fmt.Errorf("sign-in timed out after %v", timeout)
		case <-tick.C:
		}
	}
}

func inDomain(domain, want string) bool {
	domain = strings.ToLower(strings.TrimPrefix(domain, "."))
	want = strings.ToLower(want)
	return domain == want || strings.HasSuffix(domain, "."+want)
}

// saveToken writes value to <dir>/<name>.token with mode 0600. With force it
// replaces the file atomically; without, it never replaces one. Errors never
// contain the value; the operating system's errors they include name paths only.
func saveToken(dir, name, value string, force bool) (string, error) {
	content := []byte(value + "\n")
	if _, err := accounts.Read(bytes.NewReader(content)); err != nil {
		return "", errors.New("the browser's session cookie is not a valid token")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("cannot create %s: %w", dir, err)
	}
	path := filepath.Join(dir, name+".token")
	if err := checkTokenFree(path, force); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "."+name+".token-*")
	if err != nil {
		return "", fmt.Errorf("cannot write in %s: %w", dir, err)
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(content)
	if err == nil {
		err = tmp.Chmod(0600)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	switch {
	case err == nil && force:
		err = os.Rename(tmp.Name(), path)
	case err == nil:
		// Link fails if someone else created the file after the check.
		if err = os.Link(tmp.Name(), path); errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("%s already exists. Use --force to replace it", path)
		}
	}
	if err != nil {
		return "", fmt.Errorf("cannot save %s: %w", path, err)
	}
	return path, nil
}
