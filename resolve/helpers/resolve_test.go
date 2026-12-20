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
		want := "POST"
		if strings.Contains(endpoint, "/users/authenticated") {
			want = "GET"
		}
		if req.Method != want {
			t.Fatalf("unexpected method %s", req.Method)
		}
		if req.URL.String() != endpoint {
			t.Fatalf("unexpected request %v", req.URL)
		}
		if cookie, err := req.Cookie(".ROBLOSECURITY"); err != nil || cookie.Value != "test" {
			t.Fatal("request did not use the expected session cookie")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

func TestWebPlayJoinID(t *testing.T) {
	// Matches play.roblox.com: "3f" + sha256("wasm-hash-v1:" + userId)[:16].
	// Expected value from: printf 'wasm-hash-v1:1' | shasum -a 256 | cut -c1-16
	if got, want := WebPlayJoinID(1), "3ff0c2dd58d9baee7c"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestUser(t *testing.T) {
	for _, tc := range []struct{ name, target, me, want string }{
		{"follow", "8601619564", `{"id":42,"name":"viewer"}`, "https://play.roblox.com/games/start?userId=8601619564&wasmJoinId=" + WebPlayJoinID(42)},
		{"missing viewer", "8601619564", `{"name":"viewer"}`, ""},
		{"invalid target", "0", `{"id":42}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := mockResolver(t, "https://users.roblox.com/v1/users/authenticated", tc.me)
			r := NewWithToken("test")
			r.TokenFile = "missing"
			r.transport = mock.transport
			got, err := r.User(context.Background(), tc.target)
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
