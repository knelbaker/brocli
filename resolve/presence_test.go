package resolve

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPresence(t *testing.T) {
	respond := func(status int, header http.Header, body string) *http.Response {
		if header == nil {
			header = http.Header{}
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
	}
	for _, tc := range []struct {
		name      string
		responses []func() *http.Response
		inGame    bool
		limited   time.Duration
		fail      bool
	}{
		{name: "in game", responses: []func() *http.Response{func() *http.Response {
			return respond(200, nil, `{"userPresences":[{"userId":43,"userPresenceType":0},{"userId":42,"userPresenceType":2}]}`)
		}}, inGame: true},
		{name: "online", responses: []func() *http.Response{func() *http.Response {
			return respond(200, nil, `{"userPresences":[{"userId":42,"userPresenceType":1}]}`)
		}}},
		{name: "other player only", responses: []func() *http.Response{func() *http.Response {
			return respond(200, nil, `{"userPresences":[{"userId":43,"userPresenceType":2}]}`)
		}}, fail: true},
		{name: "csrf retry", responses: []func() *http.Response{
			func() *http.Response { return respond(403, http.Header{"X-Csrf-Token": {"fresh"}}, `{}`) },
			func() *http.Response {
				return respond(200, nil, `{"userPresences":[{"userId":42,"userPresenceType":2}]}`)
			},
		}, inGame: true},
		{name: "rate limited", responses: []func() *http.Response{func() *http.Response {
			return respond(429, http.Header{"Retry-After": {"900"}}, `{}`)
		}}, limited: 15 * time.Minute, fail: true},
		{name: "rate limited without header", responses: []func() *http.Response{func() *http.Response {
			return respond(429, nil, `{}`)
		}}, fail: true},
		{name: "server error", responses: []func() *http.Response{func() *http.Response {
			return respond(500, nil, `{}`)
		}}, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			r := NewWithToken("test")
			r.transport = mockTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method != "POST" || req.URL.String() != "https://presence.roblox.com/v1/presence/users" {
					t.Fatalf("unexpected request %v", req.URL)
				}
				if cookie, err := req.Cookie(".ROBLOSECURITY"); err != nil || cookie.Value != "test" {
					t.Fatal("request did not use the expected session cookie")
				}
				body, _ := io.ReadAll(req.Body)
				if string(body) != `{"userIds":[42]}` {
					t.Fatalf("unexpected body %s", body)
				}
				if calls == 1 && req.Header.Get("X-CSRF-Token") != "fresh" {
					t.Fatal("retry did not send the CSRF token")
				}
				if calls >= len(tc.responses) {
					t.Fatal("unexpected extra request")
				}
				calls++
				return tc.responses[calls-1](), nil
			})
			inGame, err := r.Presence(context.Background(), 42)
			if inGame != tc.inGame || (err != nil) != tc.fail || calls != len(tc.responses) {
				t.Fatalf("got %v, %v after %d requests", inGame, err, calls)
			}
			var limited *RateLimitError
			if errors.As(err, &limited) != strings.HasPrefix(tc.name, "rate limited") {
				t.Fatalf("unexpected rate limit result %v", err)
			}
			if limited != nil && limited.RetryAfter != tc.limited {
				t.Fatalf("got Retry-After %v", limited.RetryAfter)
			}
			if err != nil && strings.Contains(err.Error(), "test") {
				t.Fatal("error contains the session value")
			}
		})
	}
	if _, err := NewWithToken("test").Presence(context.Background(), 0); err == nil {
		t.Fatal("expected an error for user ID 0")
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{
		"":                              0,
		"30":                            30 * time.Second,
		"soon":                          0,
		"-5":                            0,
		"Sun, 20 Dec 2026 12:20:00 GMT": 20 * time.Minute,
		"Sun, 20 Dec 2026 11:00:00 GMT": 0,
	} {
		if got := retryAfter(value, now); got != want {
			t.Errorf("%q: got %v, want %v", value, got, want)
		}
	}
}

// One resolver keeps the CSRF token between calls and replaces it when a 403
// says it is stale.
func TestPresenceKeepsCSRFToken(t *testing.T) {
	current := "first"
	var sent []string
	r := NewWithToken("test")
	r.transport = mockTransport(func(req *http.Request) (*http.Response, error) {
		sent = append(sent, req.Header.Get("X-CSRF-Token"))
		if req.Header.Get("X-CSRF-Token") != current {
			return &http.Response{StatusCode: 403, Header: http.Header{"X-Csrf-Token": {current}}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"userPresences":[{"userId":42,"userPresenceType":2}]}`))}, nil
	})
	for round := range 3 {
		if round == 2 {
			current = "second"
		}
		if inGame, err := r.Presence(context.Background(), 42); !inGame || err != nil {
			t.Fatal(round, inGame, err)
		}
	}
	if want := []string{"", "first", "first", "first", "second"}; strings.Join(sent, ",") != strings.Join(want, ",") {
		t.Fatalf("sent tokens %q, want %q", sent, want)
	}
}
