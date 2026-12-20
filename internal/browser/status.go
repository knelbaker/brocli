package browser

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/chromedp/cdproto/inspector"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"roblox-cli/resolve"
)

// Row states a loaded session can have besides "Running".
const (
	StateInGame    = "In game"
	StateNotInGame = "Not in game"
	StateSignedOut = "Signed out"
	StateChallenge = "Challenge"
)

// pollPresence is the single switch for presence polling. When false, rows stay
// "Running" and the 3-minute "Not in game" rule is off too.
const pollPresence = true

// errRateLimited is wrapped by a presenceFunc error on HTTP 429.
var errRateLimited = errors.New("rate limited")

// presenceFunc reports whether userID is in a game, using that account's token.
// retryAfter is the parsed Retry-After header, or zero.
type presenceFunc func(ctx context.Context, token string, userID int64) (inGame bool, retryAfter time.Duration, err error)

// LiveState reports whether the session's page is loaded and in use.
func LiveState(state string) bool {
	return state == "Running" || state == StateInGame || state == StateNotInGame
}

// FailedState reports whether the state counts as a failed session at exit.
func FailedState(state string) bool {
	return state == "Failed" || state == StateSignedOut || state == StateChallenge
}

// The page watcher ends a session's anti-idle clicks and presence polls with
// one of these causes.
var (
	errSignedOut  = errors.New("Roblox showed its sign-in page")
	errChallenge  = errors.New("Roblox showed a challenge page")
	errTabCrashed = errors.New("tab crashed")
)

// routeState returns the row state a top-level Roblox page forces, or "".
func routeState(u *url.URL) string {
	host := u.Hostname()
	if host != "roblox.com" && !strings.HasSuffix(host, ".roblox.com") {
		return ""
	}
	// The first path segment names the route, after one optional locale.
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) > 1 && localeSegment(parts[0]) {
		parts = parts[1:]
	}
	switch strings.ToLower(parts[0]) {
	case "login":
		return StateSignedOut
	case "challenge":
		return StateChallenge
	}
	return ""
}

// localeSegment reports whether part looks like "de" or "en-us", in any case.
func localeSegment(part string) bool {
	letters := func(s string) bool {
		for _, c := range s {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
				return false
			}
		}
		return len(s) == 2
	}
	lang, region, found := strings.Cut(part, "-")
	return letters(lang) && (!found || letters(region))
}

// watchPage follows the top-level navigations and crashes of every session's
// tab. The returned context ends when the page reaches a sign-in or challenge
// route or the tab crashes; run anti-idle clicks and presence polls under it.
func (s Session) watchPage(tab context.Context) context.Context {
	active, stop := context.WithCancelCause(tab)
	frames := chromedp.Events(tab, page.FrameNavigated)
	go func() {
		for event, err := range frames {
			if err != nil || active.Err() != nil {
				return
			}
			if event.Frame == nil || event.Frame.ParentID != "" {
				continue
			}
			u, err := url.Parse(event.Frame.URL)
			if err != nil {
				continue
			}
			switch routeState(u) {
			case StateSignedOut:
				s.endPage(tab, stop, errSignedOut)
				return
			case StateChallenge:
				s.endPage(tab, stop, errChallenge)
				return
			}
		}
	}()
	crashes := chromedp.Events(tab, inspector.TargetCrashed)
	go func() {
		for _, err := range crashes {
			if err == nil {
				s.endPage(tab, stop, errTabCrashed)
			}
			return
		}
	}()
	return active
}

// endPage sets the row state for reason before it ends the work under active.
func (s Session) endPage(tab context.Context, stop context.CancelCauseFunc, reason error) {
	switch reason {
	case errTabCrashed:
		s.Progress().End("Failed", "Tab crashed", nil)
	case errSignedOut:
		s.Progress().End(StateSignedOut, reason.Error(), tab)
	case errChallenge:
		s.Progress().End(StateChallenge, reason.Error(), tab)
	}
	stop(reason)
}

// pageEnded returns why the page watcher ended active, or nil.
func pageEnded(active context.Context) error {
	switch err := context.Cause(active); err {
	case errSignedOut, errChallenge, errTabCrashed:
		return err
	}
	return nil
}

// waitPage blocks until the session ends. A crashed tab ends it, and so does a
// sign-in or challenge route in a headless session, the way a load error does.
// Visible windows stay open so the person can sign in.
func (s Session) waitPage(ctx, active context.Context, headed bool) error {
	<-active.Done()
	ended := pageEnded(active)
	if ended == nil {
		return nil
	}
	if !headed || ended == errTabCrashed {
		return ended
	}
	s.Err.Println("brocli:", ended)
	<-ctx.Done()
	return ended
}

const (
	presenceInterval    = time.Minute
	presenceMaxInterval = 10 * time.Minute
	notInGameAfter      = 3 * time.Minute
)

// watchPresence polls the account's presence from load until ctx ends. A
// Running row becomes "In game" once presence confirms it, and "Not in game"
// after two misses in a row or when it was never in game 3 minutes after
// load. Failed and rate-limited polls count toward neither rule.
func watchPresence(ctx context.Context, r Reporter, token string, userID func(context.Context, string) (int64, error), check presenceFunc) {
	if !pollPresence {
		return
	}
	loaded := time.Now()
	interval := presenceInterval
	var id int64
	seen, misses := false, 0
	for {
		var retryAfter time.Duration
		if id == 0 {
			// A failed lookup backs off like a rate-limited poll.
			var err error
			if id, err = userID(ctx, token); id > 0 {
				interval = presenceInterval
			} else {
				id, interval = 0, min(2*interval, presenceMaxInterval)
				var limited *resolve.RateLimitError
				if errors.As(err, &limited) {
					retryAfter = limited.RetryAfter
				}
			}
		}
		wait := max(interval, retryAfter)
		if id > 0 {
			inGame, retryAfter, err := check(ctx, token, id)
			switch {
			case errors.Is(err, errRateLimited):
				interval = min(2*interval, presenceMaxInterval)
				wait = max(interval, retryAfter)
			case err != nil:
			case inGame:
				interval, wait = presenceInterval, presenceInterval
				seen, misses = true, 0
				r.Presence(StateInGame)
			default:
				interval, wait = presenceInterval, presenceInterval
				misses++
				if (seen && misses >= 2) || (!seen && time.Since(loaded) >= notInGameAfter) {
					r.Presence(StateNotInGame)
				}
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// robloxUserID returns the user ID behind the account's own cookie.
func robloxUserID(ctx context.Context, token string) (int64, error) {
	user, err := resolve.AuthenticatedUser(ctx, resolve.UsersAPI, token)
	return user.ID, err
}

// robloxPresence asks presence.roblox.com with the account's own cookie. Each
// session makes one and keeps it, so the resolver's CSRF token is reused and a
// poll is one request.
func robloxPresence(token string) presenceFunc {
	resolver := resolve.NewWithToken(token)
	return func(ctx context.Context, _ string, userID int64) (bool, time.Duration, error) {
		inGame, err := resolver.Presence(ctx, userID)
		var limited *resolve.RateLimitError
		if errors.As(err, &limited) {
			return false, limited.RetryAfter, errors.Join(errRateLimited, err)
		}
		return inGame, 0, err
	}
}
