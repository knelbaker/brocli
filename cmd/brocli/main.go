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
	if len(args) != 2 {
		return errors.New("usage: brocli <placeid> <token-file>")
	}
	url, err := startURL(args[0])
	if err != nil {
		return err
	}
	token, err := readToken(args[1])
	if err != nil {
		return err
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("no-sandbox", false))
	alloc, release := chromedp.NewExecAllocator(parent, opts...)
	defer release()
	ctx, closeBrowser := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closeBrowser()
	if err := chromedp.Do(ctx); err != nil {
		return fmt.Errorf("cannot start headless Chrome or Chromium: %w", err)
	}
	load, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := setSession(load, token); err != nil {
		return err
	}
	resp, err := chromedp.Run(load, chromedp.NavigateResponse(url))
	if err != nil || resp == nil {
		return errors.New("could not load Roblox Web Play within 60 seconds")
	}
	if resp.Status >= 400 {
		return fmt.Errorf("Roblox returned HTTP %d", resp.Status)
	}
	fmt.Println("Opened Web Play in a headless browser. Press Ctrl+C to close.")
	printDetails(ctx, token, args[0])
	<-ctx.Done()
	if parent.Err() == nil {
		return errors.New("browser closed unexpectedly")
	}
	return nil
}
