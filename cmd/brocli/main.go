package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"roblox-cli/resolve/helpers"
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

type account struct {
	line          int
	token, source string
}

func readAccounts(r io.Reader) ([]account, error) {
	var accounts []account
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4102), 4102) // Allow a BOM and CRLF around a 4096-byte token.
	line := 0
	for scanner.Scan() {
		line++
		value := scanner.Text()
		if line == 1 {
			value = strings.TrimPrefix(value, "\ufeff")
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		cookie := http.Cookie{Name: ".ROBLOSECURITY", Value: value}
		if len(value) > 4096 || strings.HasPrefix(value, ".ROBLOSECURITY=") || strings.Contains(value, " ") || cookie.Valid() != nil {
			return nil, fmt.Errorf("line %d: expected a raw .ROBLOSECURITY value of at most 4096 bytes", line)
		}
		accounts = append(accounts, account{line: line, token: value})
	}
	if scanner.Err() != nil {
		return nil, fmt.Errorf("cannot read line %d or token too long", line+1)
	}
	if len(accounts) == 0 {
		return nil, errors.New("token file contains no accounts")
	}
	return accounts, nil
}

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

type launchConfig struct {
	headed       bool
	lowPower     bool
	stats        bool
	tui          bool
	byUser       bool
	id           string
	vipServerURL string
	tokenFile    string
}

func parseArgs(args []string) (launchConfig, error) {
	const usage = "usage: brocli [--headed] [--full-speed] [--stats] [--no-tui] [--vip-server-url <url>] <place-id> [file-or-directory]\n       brocli [--headed] [--full-speed] [--stats] [--no-tui] --user <user-id> [file-or-directory]\n       choose .token or .tokens files interactively by default. --no-tui and --stats require a file"
	flags := flag.NewFlagSet("brocli", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	headed := flags.Bool("headed", false, "open a visible browser")
	tui := flags.Bool("tui", true, "show the live account dashboard")
	noTUI := flags.Bool("no-tui", false, "use plain log output")
	stats := flags.Bool("stats", false, "report session and host resource usage")
	fullSpeed := flags.Bool("full-speed", false, "use the normal viewport and animation rate")
	byUser := flags.Bool("user", false, "follow a player into their server")
	vipServerURL := flags.String("vip-server-url", "", "VIP server invite URL")
	if err := flags.Parse(args); err != nil {
		return launchConfig{}, errors.New(usage)
	}
	var vipSet, explicitTUI bool
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "tui" {
			explicitTUI = true
		}
		if f.Name == "vip-server-url" {
			vipSet = true
		}
	})
	if explicitTUI && *tui && *noTUI {
		return launchConfig{}, errors.New("choose either --tui or --no-tui")
	}
	interactive := *tui && !*noTUI && (!*stats || explicitTUI)
	args = flags.Args()
	if interactive && len(args) == 1 {
		args = append(args, ".")
	}
	if len(args) != 2 || (*byUser && vipSet) {
		return launchConfig{}, errors.New(usage)
	}
	if vipSet && *vipServerURL == "" {
		return launchConfig{}, errors.New("empty VIP link")
	}
	cfg := launchConfig{
		headed:       *headed,
		stats:        *stats,
		tui:          interactive,
		lowPower:     !*headed && !*fullSpeed,
		byUser:       *byUser,
		id:           args[0],
		vipServerURL: *vipServerURL,
		tokenFile:    args[1],
	}
	if !cfg.byUser {
		if _, err := helpers.PlaceURL(cfg.id); err != nil {
			return launchConfig{}, err
		}
	}
	return cfg, nil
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
		resolver := helpers.NewWithToken(token)
		var link string
		var err error
		if cfg.byUser {
			link, err = resolver.User(ctx, cfg.id)
		} else {
			link, err = resolver.Game(ctx, cfg.id, cfg.vipServerURL)
		}
		if err != nil {
			return fmt.Errorf("could not resolve Web Play destination: %w", err)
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

func baseOptions(headed bool) []chromedp.ExecAllocatorOption {
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("no-sandbox", false), chromedp.Flag("enable-gpu", true))
	if headed {
		opts = append(opts, chromedp.VisibleWindow)
	}
	if os.Getenv("BROCLI_UNSAFE_WEBGPU") != "0" {
		fmt.Fprintln(os.Stderr, "Warning: experimental WebGPU enabled. Chromium may allow blocked adapters.")
		opts = append(opts, chromedp.Flag("enable-unsafe-webgpu", true))
	}
	return opts
}

const defaultHeadlessBackend = "gles"

func graphicsOptions(opts []chromedp.ExecAllocatorOption, headed bool, backend string) []chromedp.ExecAllocatorOption {
	// Concurrent sessions share the base flags. Append to a private array.
	opts = opts[:len(opts):len(opts)]
	if backend == "" && runtime.GOOS == "darwin" {
		backend = "0"
	}
	if !headed && backend == "" {
		backend = defaultHeadlessBackend
	}
	switch backend {
	case "0":
		// Let Chromium choose the graphics backend.
	case "swiftshader":
		opts = append(opts,
			chromedp.Flag("use-gl", "angle"),
			chromedp.Flag("use-angle", "swiftshader"),
			chromedp.Flag("use-vulkan", "swiftshader"),
			chromedp.Flag("enable-features", "Vulkan"),
		)
	default:
		opts = append(opts, chromedp.Flag("use-angle", "vulkan"))
		if !headed {
			if backend == "gles" {
				// Request WebGPU compatibility mode through ANGLE's GLES API.
				return append(opts, chromedp.Flag("use-webgpu-adapter", "opengles"),
					chromedp.Flag("force-webgpu-compat", true))
			}
			if backend == "interop" {
				// Keep Chromium's GL compositor while ANGLE uses Vulkan.
				return append(opts, chromedp.Flag("enable-features", "NetworkService,NetworkServiceInProcess,ForceEnableWebGpuInterop"))
			}
			// ANGLE alone can use Vulkan while Chromium's WebGPU path stays off.
			opts = append(opts,
				chromedp.Flag("enable-features", "NetworkService,NetworkServiceInProcess,Vulkan"),
				chromedp.Flag("disable-vulkan-surface", backend != "surface"),
			)
			if backend == "native" {
				opts = append(opts, chromedp.Flag("use-vulkan", "native"))
			}
		}
	}
	return opts
}
