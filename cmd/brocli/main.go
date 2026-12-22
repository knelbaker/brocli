// Command brocli runs Roblox Web Play for one or more accounts in Chrome or
// Chromium, with a live dashboard or plain logs.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
	"roblox-cli/internal/dashboard"
	"roblox-cli/internal/favorites"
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
	if len(args) > 0 && args[0] == "--favorite" {
		if len(args) != 2 {
			return errors.New("usage: brocli --favorite <place-id>")
		}
		added, err := favorites.Add(args[1])
		if err != nil {
			return err
		}
		if added {
			fmt.Println("Saved favorite place", args[1])
		} else {
			fmt.Println("Already a favorite:", args[1])
		}
		return nil
	}
	if len(args) > 0 && args[0] == "login" {
		return runLogin(parent, args[1:])
	}
	if len(args) == 1 && args[0] == "--check-gpu" {
		return browser.CheckGPU(parent, false)
	}
	if len(args) == 2 && ((args[0] == "--headed" && args[1] == "--check-gpu") || (args[1] == "--headed" && args[0] == "--check-gpu")) {
		return browser.CheckGPU(parent, true)
	}
	cfg, err := parseArgs(args)
	if err != nil {
		return err
	}
	var list []accounts.Account
	directory := filepath.Dir(cfg.tokenFile)
	if info, e := os.Stat(cfg.tokenFile); cfg.tui && e == nil && info.IsDir() {
		directory = cfg.tokenFile
	} else {
		list, err = accounts.Load(cfg.tokenFile)
		if err != nil {
			return err
		}
	}

	if cfg.printURL {
		return printURLs(parent, list, cfg)
	}
	if cfg.headed && runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("--headed requires a display. Run from a terminal in your Linux desktop session")
	}

	pool := &browser.Pool{Quiet: cfg.tui}
	if cfg.lowPower && (cfg.tui || len(list) > browser.AccountsPerBrowser) {
		pool.Devices = browser.GPUPreferences()
	}
	launch := newLauncher(parent, cfg, pool, cfg.lowPower && (cfg.tui || len(list) > 1))
	if cfg.tui {
		d := dashboard.New(list)
		d.ActionsDir = cfg.actionsDir
		d.ActionLog = actionLog(cfg.logsDir)
		if cfg.id == "" {
			d.DestinationLauncher = func(byUser bool, id string) browser.LaunchFunc {
				choice := cfg
				choice.byUser, choice.id, choice.vipServerURL = byUser, id, ""
				return newLauncher(parent, choice, pool, cfg.lowPower)
			}
		}
		return d.Run(parent, directory, launch)
	}
	fmt.Printf("Starting %d session(s). Press Ctrl+C to close all.\n", len(list))
	if cfg.stats {
		monitor, stop := context.WithCancel(parent)
		defer stop()
		go pool.Stats.Monitor(monitor, len(list))
	}
	return launchAll(parent, list, launch)
}
