// Package browser runs Roblox Web Play sessions in Chrome or Chromium: launch
// flags, shared browser processes, WebGPU checks, the playtest-access
// override, keep-alive clicks and resource sampling.
package browser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"roblox-cli/resolve"
)

// Reporter receives a session's progress, such as a dashboard row. page is
// the session's browser context once one exists, and nil before that.
type Reporter interface {
	Status(state string, page context.Context)
	// End sets a state the page watcher chose, with a reason that a later
	// Status("Failed") keeps.
	End(state, reason string, page context.Context)
	// Presence changes a live session between the live states only.
	Presence(state string)
	SetPlace(id, name string)
	SetAdapter(adapter string)
	SetName(name string)
	ScheduleClick(next time.Time)
}

type nopReporter struct{}

func (nopReporter) Status(string, context.Context)      {}
func (nopReporter) End(string, string, context.Context) {}
func (nopReporter) Presence(string)                     {}
func (nopReporter) SetPlace(string, string)             {}
func (nopReporter) SetAdapter(string)                   {}
func (nopReporter) SetName(string)                      {}
func (nopReporter) ScheduleClick(time.Time)             {}

// Session is one account's log output and progress reporter. A nil Report
// means plain log mode: the session also prints details a dashboard would
// otherwise show.
type Session struct {
	Out, Err *log.Logger
	Report   Reporter
	// Name identifies the account, for its console log file.
	Name string
	// Console, if set, receives every console message from the tab and its
	// workers. Writes are serialized within a session.
	Console io.Writer
}

// Quiet returns a session that discards its logs and reports to r.
func Quiet(r Reporter) Session {
	logger := log.New(io.Discard, "", 0)
	return Session{Out: logger, Err: logger, Report: r}
}

// Progress returns s.Report, or a Reporter that ignores everything.
func (s Session) Progress() Reporter {
	if s.Report == nil {
		return nopReporter{}
	}
	return s.Report
}

// LaunchFunc starts one account's session and blocks until it ends. It calls
// ready once the browser has started, which frees a startup slot.
type LaunchFunc func(ctx context.Context, token string, s Session, ready func()) error

// LaunchOne runs launch once a startup slot in starting is free. Each slot is
// held until launch calls ready or returns. A cancelled session is not an
// error, unless its page reached a sign-in or challenge route.
func LaunchOne(ctx context.Context, starting chan struct{}, token string, s Session, launch LaunchFunc) error {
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
	s.Progress().Status("Resolving", nil)
	err := launch(ctx, token, s, ready)
	// A window that hit sign-in still counts as failed after Ctrl+C.
	if ctx.Err() != nil && !errors.Is(err, errSignedOut) && !errors.Is(err, errChallenge) {
		return nil
	}
	return err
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

// RunOptions controls one Web Play session.
type RunOptions struct {
	Headed        bool
	LowPower      bool
	AllowSoftware bool // accept a software WebGPU adapter
	TrackStats    bool // include this window in Stats.Monitor reports
}

// Run signs the browser in as token, opens url and blocks until ctx ends.
// placeID is "" for follow-user URLs, which need no playtest override.
// Headless sessions fail on load or WebGPU errors; headed ones stay open so
// they can be inspected.
func (s Session) Run(parent, ctx context.Context, token, placeID, url string, opts RunOptions, ready func(), stats *Stats) error {
	if opts.LowPower {
		if err := ConfigureLowPower(ctx); err != nil {
			return fmt.Errorf("cannot configure low power mode: %w", err)
		}
	}
	if err := setSession(ctx, token); err != nil {
		return err
	}
	// Follow-user URLs carry no placeId; they pass the page's join check
	// with wasmJoinId instead of the per-place playtest override.
	if placeID != "" {
		if err := s.enablePlaytestOverride(ctx, placeID); err != nil {
			return err
		}
	}
	// Anti-idle clicks and presence polls stop when the page leaves the game.
	active := s.watchPage(ctx)
	if opts.Headed {
		s.checkBrowserAccount(ctx)
		s.watchLaunch(ctx)
	}
	// Lifecycle lines can start soon after the page loads, so listen first.
	// The row stays "Loading" until they say the game is rendering.
	lifecycleLines := make(chan string, 64)
	var consoleMu sync.Mutex
	go watchConsole(active, func(l consoleLine) {
		if s.Console != nil {
			consoleMu.Lock()
			writeConsole(s.Console, l)
			consoleMu.Unlock()
		}
		if isLifecycle(l.text) {
			select {
			case lifecycleLines <- l.text:
			default: // the watcher is far behind; drop rather than block
			}
		}
	})
	go s.watchLifecycle(active, ctx, lifecycleLines, token, placeID)
	load, cancel := context.WithTimeout(active, 60*time.Second)
	resp, err := chromedp.Run(load, chromedp.NavigateResponse(url))
	cancel()
	var loadErr error
	ended := pageEnded(active)
	switch {
	case ended != nil:
		if !opts.Headed || ended == errTabCrashed {
			return ended
		}
	case errors.Is(err, context.DeadlineExceeded):
		loadErr = errors.New("Web Play timed out after 60 seconds")
	case err != nil || resp == nil:
		loadErr = errors.New("could not load Roblox Web Play")
	case resp.Status >= 400:
		loadErr = fmt.Errorf("Roblox returned HTTP %d", resp.Status)
	default:
		s.Out.Printf("Web Play page loaded (HTTP %d).\n", resp.Status)
	}
	if loadErr != nil {
		if !opts.Headed {
			return loadErr
		}
		s.Err.Println("brocli:", loadErr)
	}
	if !opts.Headed {
		if err := s.checkWebGPU(ctx, opts.AllowSoftware); err != nil {
			return err
		}
	}
	ready()
	if loadErr != nil {
		s.Progress().Status("Load error", ctx)
	} else if pageEnded(active) == nil {
		if opts.Headed && s.Report != nil {
			go s.readAdapter(ctx)
		}
		if opts.TrackStats {
			unregister := stats.track(ctx, s)
			defer unregister()
		}
		stats.active.Add(1)
		defer stats.active.Add(-1)
		go keepGameActive(active, s.Progress(), s.clickGame)
		// Plain log mode has no rows to show presence in.
		if s.Report != nil {
			go watchPresence(active, s.Report, token, robloxUserID, robloxPresence(token))
		}
	}
	s.printDetails(ctx, token, placeID)
	if err := s.waitPage(ctx, active, opts.Headed); err != nil {
		return err
	}
	if parent.Err() == nil && !opts.Headed {
		return errors.New("browser closed unexpectedly")
	}
	return nil
}

func (s Session) printDetails(ctx context.Context, token, placeID string) {
	// Dashboards resolve names independently, before browser startup.
	if s.Report == nil {
		if name, err := resolve.Username(ctx, token); err != nil {
			s.Out.Printf("Username: unavailable (%v)\n", err)
		} else {
			s.Out.Printf("Username: %q\n", name)
		}
	}
	if placeID == "" {
		return
	}
	if name, err := resolve.PlaceName(ctx, token, placeID); err != nil {
		s.Out.Printf("Requested place: %s (%v)\n", placeID, err)
	} else {
		s.Progress().SetPlace(placeID, name)
		s.Out.Printf("Requested place: %q (%s)\n", name, placeID)
	}
}
