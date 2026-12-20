package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

type sessionLog struct {
	out, err *log.Logger
	row      *accountRow
}

type launchFunc func(context.Context, string, sessionLog, func()) error

func launchOne(ctx context.Context, starting chan struct{}, token string, logs sessionLog, launch launchFunc) error {
	select {
	case starting <- struct{}{}:
	case <-ctx.Done():
		return nil
	}
	// A launch can fail before it signals readiness, including during fallback.
	ready := sync.OnceFunc(func() { <-starting })
	defer ready()
	if ctx.Err() != nil {
		return nil
	}
	logs.row.status("Resolving", nil)
	err := launch(ctx, token, logs, ready)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func launchAll(ctx context.Context, accounts []account, launch launchFunc) error {
	starting := make(chan struct{}, 2)
	results := make(chan error, len(accounts))
	for _, a := range accounts {
		go func() {
			prefix := ""
			if len(accounts) > 1 {
				prefix = fmt.Sprintf("[line %d] ", a.line)
			}
			logs := sessionLog{out: log.New(os.Stdout, prefix, 0), err: log.New(os.Stderr, prefix, 0)}
			err := launchOne(ctx, starting, a.token, logs, launch)
			if err != nil {
				logs.err.Println("brocli:", err)
			}
			results <- err
		}()
	}
	failed := 0
	for range accounts {
		if <-results != nil {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d browser sessions failed", failed, len(accounts))
	}
	return nil
}

func setSession(ctx context.Context, token string) error {
	_, err := chromedp.Call(ctx, network.SetCookies, network.SetCookiesParams{
		Cookies: []*network.CookieParam{{
			Name: ".ROBLOSECURITY", Value: token, Domain: ".roblox.com",
			Path: "/", Secure: true, HTTPOnly: true,
		}},
	})
	if err != nil {
		return errors.New("browser could not set the session cookie")
	}
	return nil
}

func (logs sessionLog) runBrowser(parent, ctx context.Context, token, placeID, url string, cfg launchConfig, allowSoftware bool, ready func(), stats *sessionStats) error {
	headed := cfg.headed
	if cfg.lowPower {
		if err := configureLowPower(ctx); err != nil {
			return fmt.Errorf("cannot configure low power mode: %w", err)
		}
	}
	if err := setSession(ctx, token); err != nil {
		return err
	}
	// Follow-user URLs carry no placeId; they pass the page's join check
	// with wasmJoinId instead of the per-place playtest override.
	if placeID != "" {
		if err := logs.enablePlaytestOverride(ctx, placeID); err != nil {
			return err
		}
	}
	if headed {
		logs.checkBrowserAccount(ctx)
		logs.watchLaunch(ctx)
	}
	load, cancel := context.WithTimeout(ctx, 60*time.Second)
	resp, err := chromedp.Run(load, chromedp.NavigateResponse(url))
	cancel()
	var loadErr error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		loadErr = errors.New("Web Play timed out after 60 seconds")
	case err != nil || resp == nil:
		loadErr = errors.New("could not load Roblox Web Play")
	case resp.Status >= 400:
		loadErr = fmt.Errorf("Roblox returned HTTP %d", resp.Status)
	default:
		logs.out.Printf("Web Play page loaded (HTTP %d).\n", resp.Status)
	}
	if loadErr != nil {
		if !headed {
			return loadErr
		}
		logs.err.Println("brocli:", loadErr)
	}
	if !headed {
		if err := logs.checkWebGPU(ctx, allowSoftware); err != nil {
			return err
		}
	}
	ready()
	if loadErr != nil {
		logs.row.status("Load error", ctx)
	} else {
		logs.row.status("Running", ctx)
		if headed && logs.row != nil {
			go logs.row.readAdapter(ctx)
		}
		if cfg.stats && !cfg.tui {
			unregister := stats.track(ctx, logs)
			defer unregister()
		}
		stats.active.Add(1)
		defer stats.active.Add(-1)
		go logs.row.keepGameActive(ctx, logs.clickGame)
	}
	logs.printDetails(ctx, token, placeID)
	<-ctx.Done()
	if parent.Err() == nil && !headed {
		return errors.New("browser closed unexpectedly")
	}
	return nil
}
