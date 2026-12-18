package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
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

func readToken(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot open token file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 {
		return "", errors.New("cannot read token file or file exceeds 4096 bytes")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	token := bytes.TrimSpace(data)
	if len(token) == 0 || bytes.ContainsAny(token, ";\r\n\t ") || bytes.HasPrefix(token, []byte(".ROBLOSECURITY=")) {
		return "", errors.New("file must contain only the raw .ROBLOSECURITY value")
	}
	return string(token), nil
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
	token, err := readToken(args[1])
	if err != nil {
		return err
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("no-sandbox", false),
		chromedp.Flag("enable-gpu", true),
		// Keep chromedp's default features when adding Vulkan.
		chromedp.Flag("enable-features", "NetworkService,NetworkServiceInProcess,Vulkan"),
		// Keep Vulkan available without presenting through a Vulkan swapchain.
		chromedp.Flag("disable-vulkan-surface", true),
	)
	if os.Getenv("BROCLI_UNSAFE_WEBGPU") != "0" {
		fmt.Fprintln(os.Stderr, "Warning: experimental WebGPU enabled. Chromium may allow blocked adapters.")
		opts = append(opts, chromedp.Flag("enable-unsafe-webgpu", true))
	}
	if headed {
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("--headed requires a display. Run from a terminal in your Linux desktop session")
		}
		opts = append(opts, chromedp.VisibleWindow)
	}
	if (!headed && os.Getenv("DISPLAY") == "") || os.Getenv("BROCLI_VULKAN_ANGLE") == "1" {
		opts = append(opts, chromedp.Flag("use-angle", "vulkan"))
	}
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
		checkBrowserAccount(ctx)
		watchLaunch(ctx)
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
		fmt.Printf("Web Play page loaded (HTTP %d).\n", resp.Status)
	}
	if loadErr != nil {
		if !headed {
			return loadErr
		}
		fmt.Fprintln(os.Stderr, "brocli:", loadErr)
	}
	if loadErr == nil {
		if err := checkWebGPU(ctx); err != nil {
			if !headed {
				return err
			}
			fmt.Fprintln(os.Stderr, "brocli:", err)
		}
	}
	fmt.Println("Press Ctrl+C to close the browser.")
	printDetails(ctx, token, args[0])
	<-ctx.Done()
	if parent.Err() == nil && !headed {
		return errors.New("browser closed unexpectedly")
	}
	return nil
}
