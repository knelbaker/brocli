package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/systeminfo"
	"github.com/chromedp/chromedp"
)

// Log only the host and status. Join URLs and headers can contain secrets.
func watchLaunch(ctx context.Context) {
	frames := chromedp.Events(ctx, page.FrameNavigated)
	go func() {
		for event, err := range frames {
			if err != nil {
				return
			}
			if event.Frame == nil || event.Frame.ParentID != "" {
				continue
			}
			u, err := url.Parse(event.Frame.URL)
			if err != nil || u.Hostname() == "" {
				continue
			}
			label := u.Hostname()
			if strings.HasPrefix(u.Path, "/login") {
				label += " (login page)"
			}
			fmt.Fprintln(os.Stderr, "Page navigation:", label)
		}
	}()

	responses := chromedp.Events(ctx, network.ResponseReceived)
	go func() {
		for event, err := range responses {
			if err != nil {
				return
			}
			r := event.Response
			if r == nil || r.Status < 400 {
				continue
			}
			u, err := url.Parse(r.URL)
			if err == nil && (u.Hostname() == "roblox.com" || strings.HasSuffix(u.Hostname(), ".roblox.com")) {
				fmt.Fprintf(os.Stderr, "Roblox request: HTTP %d from %s (%s)\n", r.Status, u.Hostname(), event.Type)
			}
		}
	}()
	go watchGPU(ctx)
}

func watchGPU(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var previous int64
	for {
		result, err := chromedp.CallBrowser(ctx, systeminfo.GetProcessInfo, cdp.Empty{})
		if err != nil {
			return
		}
		for _, process := range result.ProcessInfo {
			if process == nil || !strings.EqualFold(process.Type, "GPU") {
				continue
			}
			if previous != 0 && previous != process.ID {
				fmt.Fprintln(os.Stderr, "Chromium GPU process restarted. Check chrome://gpu for driver errors.")
			}
			previous = process.ID
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
