package helpers

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (f mockTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func mockResolver(t *testing.T, endpoint, body string) *Resolver {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.token")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	return &Resolver{TokenFile: path, transport: mockTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.String() != endpoint {
			t.Fatalf("unexpected request %v", req.URL)
		}
		if cookie, err := req.Cookie(".ROBLOSECURITY"); err != nil || cookie.Value != "test" {
			t.Fatal("request did not use the expected session cookie")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

func TestUser(t *testing.T) {
	for _, tc := range []struct{ name, presence, want string }{
		{"visible", `{"userId":42,"userPresenceType":2,"placeId":123,"gameId":"job"}`, "https://play.roblox.com/games/start?placeId=123&gameInstanceId=job"},
		{"hidden", `{"userId":42,"userPresenceType":2,"placeId":123,"gameId":null}`, ""},
		{"offline stale location", `{"userId":42,"userPresenceType":0,"placeId":123,"gameId":"job"}`, ""},
		{"other player", `{"userId":43,"userPresenceType":2,"placeId":123,"gameId":"job"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := mockResolver(t, "https://presence.roblox.com/v1/presence/users", `{"userPresences":[`+tc.presence+`]}`)
			r := NewWithToken("test")
			r.TokenFile = "missing"
			r.transport = mock.transport
			got, err := r.User(context.Background(), "42")
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}

func TestGame(t *testing.T) {
	const base = "https://play.roblox.com/games/start?placeId=123"
	const direct = "https://www.roblox.com/games/123?privateServerLinkCode=a%26b"
	const share = "https://www.roblox.com/share?code=example&type=Server"
	for _, tc := range []struct{ name, id, link, want string }{
		{"plain", "123", "", base},
		{"invalid", "0", "", ""},
		{"direct", "123", direct, base + "&privateServerLinkCode=a%26b"},
		{"mismatch", "456", direct, ""},
		{"wrong host", "123", "https://example.org/games/123?privateServerLinkCode=abc", ""},
		{"share", "123", share, base + "&privateServerLinkCode=9007199254740993"},
		{"share mismatch", "456", share, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Resolver{TokenFile: "missing"}
			if tc.link == share {
				r = mockResolver(t, "https://apis.roblox.com/sharelinks/v1/resolve-link", `{"privateServerInviteData":{"status":"Valid","placeId":123,"linkCode":9007199254740993}}`)
			}
			got, err := r.Game(context.Background(), tc.id, tc.link)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}
