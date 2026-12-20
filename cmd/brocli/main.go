package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"roblox-cli/resolve"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "brocli:", err)
		os.Exit(1)
	}
}

func run(parent context.Context, args []string) error {
	if len(args) == 1 && args[0] == "--check-gpu" {
		return checkGPU(parent, false)
	}
	if len(args) == 2 && ((args[0] == "--headed" && args[1] == "--check-gpu") || (args[1] == "--headed" && args[0] == "--check-gpu")) {
		return checkGPU(parent, true)
	}
	cfg, err := parseArgs(args)
	if err != nil {
		return err
	}
	var accounts []account
	directory := filepath.Dir(cfg.tokenFile)
	if info, e := os.Stat(cfg.tokenFile); cfg.tui && e == nil && info.IsDir() {
		directory = cfg.tokenFile
	} else {
		accounts, err = loadAccounts(cfg.tokenFile)
		if err != nil {
			return err
		}
	}

	if cfg.printURL {
		return printURLs(parent, accounts, cfg)
	}

	if cfg.headed && runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("--headed requires a display. Run from a terminal in your Linux desktop session")
	}
	backend := os.Getenv("BROCLI_VULKAN_ANGLE")
	base := baseOptions(cfg.headed)
	var pool browserPool
	if cfg.lowPower {
		base = lowPowerOptions(base)
		if cfg.tui || len(accounts) > accountsPerBrowser {
			pool.devices = gpuPreferences()
		}
	}
	shared := cfg.lowPower && (cfg.tui || len(accounts) > 1)
	launch := func(ctx context.Context, token string, logs sessionLog, ready func()) error {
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
			logs.row.setPlace("", "Following user "+cfg.id)
		} else {
			logs.row.setPlace(placeID, "")
		}
		return logs.withGPUFallback(ctx, cfg.headed, backend, func(mode string) error {
			logs.row.status("Starting", nil)
			opts := graphicsOptions(base, cfg.headed, mode)
			session, closeSession, err := pool.open(parent, ctx, mode, opts, shared)
			if err != nil {
				return err
			}
			defer closeSession()
			logs.row.status("Loading", session)
			return logs.runBrowser(ctx, session, token, placeID, link, cfg, mode == "" || mode == "swiftshader", ready, &pool.stats)
		})
	}
	if cfg.tui {
		pool.ui = newDashboard(accounts)
		return pool.ui.run(parent, directory, launch)
	}
	fmt.Printf("Starting %d session(s). Press Ctrl+C to close all.\n", len(accounts))
	if cfg.stats {
		monitor, stop := context.WithCancel(parent)
		defer stop()
		go pool.stats.monitor(monitor, len(accounts))
	}
	return launchAll(parent, accounts, launch)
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
func printURLs(ctx context.Context, accounts []account, cfg launchConfig) error {
	failed := 0
	for _, a := range accounts {
		prefix := ""
		if len(accounts) > 1 {
			prefix = fmt.Sprintf("[line %d] ", a.line)
		}
		link, err := resolveLink(ctx, a.token, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%sbrocli: %v\n", prefix, err)
			failed++
			continue
		}
		fmt.Println(prefix + link)
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d lookups failed", failed, len(accounts))
	}
	return nil
}
