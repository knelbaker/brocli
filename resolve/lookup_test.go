package resolve

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAuthenticatedUser(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   User
		err    error
	}{
		{name: "success", status: 200, body: `{"id":42,"name":"Alice","displayName":"A"}`, want: User{42, "Alice"}},
		{name: "expired", status: 401, body: `{"errors":[{"code":0}]}`, err: ErrExpired},
		{name: "missing id", status: 200, body: `{"name":"Alice"}`},
		{name: "missing name", status: 200, body: `{"id":42}`},
		{name: "server error", status: 500, body: `private-token`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/users/authenticated" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				if cookie, err := r.Cookie(".ROBLOSECURITY"); err != nil || cookie.Value != "private-token" {
					t.Error("request did not use the expected session cookie")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			user, err := AuthenticatedUser(t.Context(), server.URL, "private-token")
			if tc.want.ID != 0 {
				if err != nil || user != tc.want {
					t.Fatal(user, err)
				}
				return
			}
			if err == nil || (tc.err != nil && !errors.Is(err, tc.err)) || strings.Contains(err.Error(), "private") {
				t.Fatal(user, err)
			}
		})
	}
}

// A 429 from the users endpoint carries Retry-After the way the request
// helper's does, and keeps lookup's short error text.
func TestAuthenticatedUserRateLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	_, err := AuthenticatedUser(t.Context(), server.URL, "private-token")
	var limited *RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter != 7*time.Second || errors.Is(err, ErrExpired) || err.Error() != "HTTP 429" {
		t.Fatal(err)
	}
}

func TestPlayerID(t *testing.T) {
	old := detailsClient.Transport
	defer func() { detailsClient.Transport = old }()
	for _, tc := range []struct{ body, want string }{
		{`{"data":[{"name":"Alice","id":9876543210}]}`, "9876543210"},
		{`{"data":[]}`, ""},
		{`{"data":[{"name":"Bob","displayName":"Alice","id":123}]}`, ""},
	} {
		detailsClient.Transport = mockTransport(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || r.URL.String() != UsersAPI+"/v1/usernames/users" || r.Header.Get("Cookie") != "" || !strings.Contains(string(body), `"usernames":["alice"]`) {
				t.Fatal("unexpected username request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})
		if got, err := PlayerID(t.Context(), "alice"); got != tc.want || (err != nil) != (tc.want == "") {
			t.Fatal(got, err)
		}
	}
}
