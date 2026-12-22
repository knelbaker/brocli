package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
	"roblox-cli/resolve"
)

// newLauncher returns the per-account launch used by both the dashboard and
// plain log mode: resolve the destination as that account, open a browser
// window (shared when shared is set), and run Web Play in it.
func newLauncher(parent context.Context, cfg launchConfig, pool *browser.Pool, shared bool) browser.LaunchFunc {
	backend := os.Getenv("BROCLI_VULKAN_ANGLE")
	base := browser.BaseOptions(cfg.headed)
	if cfg.lowPower {
		base = browser.LowPowerOptions(base)
	}
	return func(ctx context.Context, token string, s browser.Session, ready func()) error {
		link, err := resolveLink(ctx, token, cfg)
		if err != nil {
			return err
		}
		destination, err := url.Parse(link)
		if err != nil {
			return errors.New("resolver returned an invalid Web Play URL")
		}
		placeID := destination.Query().Get("placeId")
		if placeID == "" && cfg.byUser {
			s.Progress().SetPlace("", "Following user "+cfg.id)
		} else {
			s.Progress().SetPlace(placeID, "")
		}
		if cfg.logsDir != "" {
			f, err := openConsoleLog(cfg.logsDir, s.Name, placeID)
			if err != nil {
				s.Err.Println("brocli: console log:", err)
			} else {
				defer f.Close()
				s.Console = f
			}
		}
		return s.WithGPUFallback(ctx, cfg.headed, backend, func(mode string) error {
			s.Progress().Status("Starting", nil)
			opts := browser.GraphicsOptions(base, cfg.headed, mode)
			window, closeWindow, err := pool.Open(parent, ctx, mode, opts, shared)
			if err != nil {
				return err
			}
			defer closeWindow()
			s.Progress().Status("Loading", window)
			return s.Run(ctx, window, token, placeID, link, browser.RunOptions{
				Headed:        cfg.headed,
				LowPower:      cfg.lowPower,
				AllowSoftware: mode == "" || mode == "swiftshader",
				TrackStats:    cfg.stats && !cfg.tui,
			}, ready, &pool.Stats)
		})
	}
}

// launchAll runs every account with plain logs, at most two starting at once,
// and waits for all of them to end.
func launchAll(ctx context.Context, list []accounts.Account, launch browser.LaunchFunc) error {
	starting := make(chan struct{}, 2)
	results := make(chan error, len(list))
	for _, a := range list {
		go func() {
			prefix := ""
			if len(list) > 1 {
				prefix = fmt.Sprintf("[line %d] ", a.Line)
			}
			s := browser.Session{Out: log.New(os.Stdout, prefix, 0), Err: log.New(os.Stderr, prefix, 0), Name: a.Label()}
			if s.Name == "" {
				s.Name = fmt.Sprintf("line-%d", a.Line)
			}
			err := browser.LaunchOne(ctx, starting, a.Token, s, launch)
			if err != nil {
				s.Err.Println("brocli:", err)
			}
			results <- err
		}()
	}
	failed := 0
	for range list {
		if <-results != nil {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d browser sessions failed", failed, len(list))
	}
	return nil
}

// resolveLink asks Roblox, as the given account, for the Web Play URL of cfg's
// destination. Follow URLs are tied to that account (see resolve.FollowURL).
func resolveLink(ctx context.Context, token string, cfg launchConfig) (string, error) {
	resolver := resolve.NewWithToken(token)
	var link string
	var err error
	if cfg.byUser {
		link, err = resolver.User(ctx, cfg.id)
	} else {
		link, err = resolver.Game(ctx, cfg.id, cfg.vipServerURL)
	}
	if err != nil {
		return "", fmt.Errorf("could not resolve Web Play destination: %w", err)
	}
	return link, nil
}

// printURLs resolves the destination for each account and prints its URL
// without starting a browser. Open each URL only in a browser signed in to the
// account it was printed for.
func printURLs(ctx context.Context, list []accounts.Account, cfg launchConfig) error {
	failed := 0
	for _, a := range list {
		prefix := ""
		if len(list) > 1 {
			prefix = fmt.Sprintf("[line %d] ", a.Line)
		}
		link, err := resolveLink(ctx, a.Token, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%sbrocli: %v\n", prefix, err)
			failed++
			continue
		}
		fmt.Println(prefix + link)
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d lookups failed", failed, len(list))
	}
	return nil
}

// openConsoleLog opens dir/<name>.log for appending and writes a header for
// this session. name is the account file's name; its extension and any
// characters unsafe in a file name are dropped.
func openConsoleLog(dir, name, placeID string) (*os.File, error) {
	f, err := openLog(dir, name, ".log")
	if err != nil {
		return nil, err
	}
	destination := "place " + placeID
	if placeID == "" {
		destination = "no place ID (following a user or VIP link)"
	}
	fmt.Fprintf(f, "\n=== session started %s, %s\n", time.Now().Format("2006-01-02 15:04:05"), destination)
	return f, nil
}

// actionLog returns the dashboard's opener for dir/<name>.action.log, beside
// the account's console log, or nil when dir is "".
func actionLog(dir string) func(string) (io.WriteCloser, error) {
	if dir == "" {
		return nil
	}
	return func(name string) (io.WriteCloser, error) { return openLog(dir, name, ".action.log") }
}

// openLog opens dir/<name><ext> for appending, named as openConsoleLog says.
func openLog(dir, name, ext string) (*os.File, error) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	base = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, base)
	base = strings.TrimLeft(base, ".")
	if base == "" {
		base = "account"
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("cannot create %s", dir)
	}
	path := filepath.Join(dir, base+ext)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cannot open %s", path)
	}
	return f, nil
}
