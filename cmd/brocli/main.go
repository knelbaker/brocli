package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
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

func startURL(place string) (string, error) {
	id, err := strconv.ParseUint(place, 10, 64)
	if err != nil || id == 0 {
		return "", errors.New("place ID must be a positive decimal number")
	}
	return "https://play.roblox.com/games/start?placeId=" + place, nil
}

type account struct {
	line  int
	token string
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
}

func launchAll(ctx context.Context, accounts []account, launch func(context.Context, string, sessionLog) error) error {
	results := make(chan error, len(accounts))
	for _, a := range accounts {
		go func() {
			prefix := ""
			if len(accounts) > 1 {
				prefix = fmt.Sprintf("[line %d] ", a.line)
			}
			logs := sessionLog{log.New(os.Stdout, prefix, 0), log.New(os.Stderr, prefix, 0)}
			err := launch(ctx, a.token, logs)
			if ctx.Err() != nil {
				err = nil
			}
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

func run(parent context.Context, args []string) error {
	headed := len(args) > 0 && args[0] == "--headed"
	if headed {
		args = args[1:]
	}
	if len(args) != 2 {
		return errors.New("usage: brocli [--headed] <placeid> <token-file>")
	}
	url, err := startURL(args[0])
	if err != nil {
		return err
	}
	file, err := os.Open(args[1])
	if err != nil {
		return errors.New("cannot open token file")
	}
	accounts, err := readAccounts(file)
	file.Close()
	if err != nil {
		return err
	}

	if headed && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("--headed requires a display. Run from a terminal in your Linux desktop session")
	}
	opts := browserOptions(headed)
	fmt.Printf("Launching %d browser(s). Press Ctrl+C to close all.\n", len(accounts))
	return launchAll(parent, accounts, func(ctx context.Context, token string, logs sessionLog) error {
		return logs.runBrowser(ctx, token, args[0], url, headed, opts)
	})
}

func (logs sessionLog) runBrowser(parent context.Context, token, placeID, url string, headed bool, opts []chromedp.ExecAllocatorOption) error {
	alloc, release := chromedp.NewExecAllocator(parent, opts...)
	defer release()
	ctx, closeBrowser := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closeBrowser()
	if err := chromedp.Do(ctx); err != nil {
		return fmt.Errorf("cannot start Chrome or Chromium: %w", err)
	}
	if err := setSession(ctx, token); err != nil {
		return err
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
		if err := logs.checkWebGPU(ctx); err != nil {
			return err
		}
	}
	logs.printDetails(ctx, token, placeID)
	<-ctx.Done()
	if parent.Err() == nil && !headed {
		return errors.New("browser closed unexpectedly")
	}
	return nil
}

func browserOptions(headed bool) []chromedp.ExecAllocatorOption {
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("no-sandbox", false), chromedp.Flag("enable-gpu", true))
	if headed {
		opts = append(opts, chromedp.VisibleWindow)
	}
	if os.Getenv("BROCLI_UNSAFE_WEBGPU") != "0" {
		fmt.Fprintln(os.Stderr, "Warning: experimental WebGPU enabled. Chromium may allow blocked adapters.")
		opts = append(opts, chromedp.Flag("enable-unsafe-webgpu", true))
	}
	switch os.Getenv("BROCLI_VULKAN_ANGLE") {
	case "0":
		// Let Chromium choose the graphics backend.
	case "1":
		opts = append(opts, chromedp.Flag("use-angle", "vulkan"))
	default:
		opts = append(opts,
			chromedp.Flag("use-gl", "angle"),
			chromedp.Flag("use-angle", "swiftshader"),
			chromedp.Flag("use-vulkan", "swiftshader"),
			chromedp.Flag("enable-features", "Vulkan"),
		)
	}
	return opts
}
