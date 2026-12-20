package browser

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/systeminfo"
	"github.com/chromedp/chromedp"
)

// Check the browser cookie independently of the Go HTTP client's lookup.
func (s Session) checkBrowserAccount(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	const endpoint = "https://users.roblox.com/v1/users/authenticated"
	resp, err := chromedp.Run(ctx, chromedp.NavigateResponse(endpoint))
	if err != nil || resp == nil || resp.URL != endpoint {
		s.Out.Println("Browser account: check inconclusive")
		return
	}
	if resp.Status != 200 {
		s.Out.Printf("Browser account: HTTP %d\n", resp.Status)
		return
	}
	name, err := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.parse(document.body.innerText).name`))
	if err != nil || name == "" {
		s.Out.Println("Browser account: HTTP 200, username unavailable")
		return
	}
	s.Progress().SetName(name)
	s.Out.Printf("Browser account: %q\n", name)
}

// Only print known route components. URLs can contain launch credentials.
func routeLabel(u *url.URL) string {
	label := u.Hostname()
	for _, part := range strings.Split(u.Path, "/") {
		switch part {
		case "login", "games", "start", "home", "challenge", "error", "request-error",
			"web-play", "webplay", "gamejoin", "join-game", "authentication-ticket",
			"multiget-place-details", "playability-status", "permissions", "presence",
			"favorites", "votes", "recommendations", "user-settings", "user-agreements":
			label += "/" + part
		}
	}
	return label
}

func (s Session) watchLaunch(ctx context.Context) {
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
			s.Err.Println("Page navigation:", routeLabel(u))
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
				s.Err.Printf("Roblox request: HTTP %d from %s (%s)\n", r.Status, routeLabel(u), event.Type)
			}
		}
	}()
	go s.watchGPU(ctx)
}

func (s Session) watchGPU(ctx context.Context) {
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
				s.Err.Println("Chromium GPU process restarted. Check chrome://gpu for driver errors.")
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
