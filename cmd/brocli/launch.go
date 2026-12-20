package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"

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
			s := browser.Session{Out: log.New(os.Stdout, prefix, 0), Err: log.New(os.Stderr, prefix, 0)}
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
