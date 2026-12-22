package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"roblox-cli/resolve"
)

const (
	playtestAccessHost = "apis.roblox.com"
	playtestAccessPath = "/guac-v2/v1/playtest-access/"
	playtestAccessBody = `{"hasAccess":true}`
)

func playtestAccessURLPattern(placeID string) (string, error) {
	if _, err := resolve.PlaceURL(placeID); err != nil {
		return "", err
	}
	return "https://" + playtestAccessHost + playtestAccessPath + placeID + "*", nil
}

func matchesPlaytestAccess(rawURL, placeID string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return u.Scheme == "https" &&
		u.Hostname() == playtestAccessHost &&
		(u.Port() == "" || u.Port() == "443") &&
		u.Path == playtestAccessPath+placeID
}

func requestHeader(headers network.Headers, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

func isRobloxOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		(u.Port() != "" && u.Port() != "443") ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	return host == "roblox.com" || strings.HasSuffix(host, ".roblox.com")
}

func playtestResponseHeaders(reqHeaders network.Headers) []*fetch.HeaderEntry {
	headers := []*fetch.HeaderEntry{
		{Name: "Content-Type", Value: "application/json"},
	}
	origin := requestHeader(reqHeaders, "Origin")
	if origin == "" {
		origin = "https://play.roblox.com"
	} else if !isRobloxOrigin(origin) {
		return headers
	}
	return append(headers,
		&fetch.HeaderEntry{Name: "Access-Control-Allow-Origin", Value: origin},
		&fetch.HeaderEntry{Name: "Access-Control-Allow-Credentials", Value: "true"},
		&fetch.HeaderEntry{Name: "Vary", Value: "Origin"},
	)
}

// interceptionStays reports whether request interception stays on after the
// playtest answer has been served. By default it is switched off again: while
// the Fetch domain is enabled every request of the tab goes through DevTools'
// interception code in the browser process, and when Chrome's check there
// trips ("Received bad user message: DevTools: Duplicate request ID") the
// browser ends its network service, which disconnects the game. Set
// BROCLI_KEEP_INTERCEPTION=1 to keep it on for the whole session as before.
func interceptionStays(getenv func(string) string) bool {
	v := getenv("BROCLI_KEEP_INTERCEPTION")
	return v != "" && v != "0"
}

func (s Session) enablePlaytestOverride(ctx context.Context, placeID string) error {
	pattern, err := playtestAccessURLPattern(placeID)
	if err != nil {
		return fmt.Errorf("invalid place ID for playtest override: %w", err)
	}
	paused := chromedp.Events(ctx, fetch.RequestPaused)
	_, err = chromedp.Call(ctx, fetch.Enable, fetch.EnableParams{
		Patterns: []*fetch.RequestPattern{{
			URLPattern:   pattern,
			RequestStage: fetch.RequestStageRequest,
		}},
	})
	if err != nil {
		return errors.New("browser could not enable playtest access override")
	}
	go func() {
		for event, err := range paused {
			if err != nil {
				return
			}
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if event.Request != nil && event.Request.Method == http.MethodGet && matchesPlaytestAccess(event.Request.URL, placeID) {
				_, err = chromedp.Call(callCtx, fetch.FulfillRequest, fetch.FulfillRequestParams{
					RequestID:       event.RequestID,
					ResponseCode:    http.StatusOK,
					ResponseHeaders: playtestResponseHeaders(event.Request.Headers),
					Body:            []byte(playtestAccessBody),
				})
				if err == nil {
					s.Out.Printf("Overrode playtest access for place %s.\n", placeID)
					if !interceptionStays(os.Getenv) {
						// The page asks once per load. Disabling also lets any
						// other paused request go on.
						if _, err := chromedp.Call(callCtx, fetch.Disable, cdp.Empty{}); err != nil {
							if ctx.Err() == nil {
								s.Err.Printf("Could not switch request interception off: %v\n", err)
							}
						} else {
							s.Out.Println("Request interception is off again.")
							cancel()
							return
						}
					}
				} else if ctx.Err() == nil {
					s.Err.Printf("Could not override playtest access for place %s: %v\n", placeID, err)
				}
			} else {
				if _, err := chromedp.Call(callCtx, fetch.ContinueRequest, fetch.ContinueRequestParams{
					RequestID: event.RequestID,
				}); err != nil && ctx.Err() == nil {
					s.Err.Printf("Could not continue playtest access request: %v\n", err)
				}
			}
			cancel()
		}
	}()
	return nil
}
