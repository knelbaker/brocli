package resolve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Only send the session cookie to the fixed Roblox endpoints below.
var detailsClient = &http.Client{
	Timeout: 8 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func lookup(ctx context.Context, url, token string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return errors.New("invalid request")
	}
	req.AddCookie(&http.Cookie{Name: ".ROBLOSECURITY", Value: token})
	return lookupRequest(req, result)
}

// PlayerID looks up an exact username without sending an account cookie.
func PlayerID(ctx context.Context, name string) (string, error) {
	body, err := json.Marshal(map[string]any{"usernames": []string{name}, "excludeBannedUsers": true})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, UsersAPI+"/v1/usernames/users", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	var result struct{ Data []User }
	if err := lookupRequest(req, &result); err != nil {
		return "", fmt.Errorf("Username lookup failed: %w", err)
	}
	if len(result.Data) != 1 || result.Data[0].ID <= 0 || !strings.EqualFold(result.Data[0].Name, name) {
		return "", errors.New("Username not found. Check the account name.")
	}
	return strconv.FormatInt(result.Data[0].ID, 10), nil
}

func lookupRequest(req *http.Request, result any) error {
	resp, err := detailsClient.Do(req)
	if err != nil {
		return errors.New("request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return lookupLimit{&RateLimitError{Path: req.URL.Path, RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(result); err != nil {
		return errors.New("unexpected response")
	}
	return nil
}

// lookupLimit is lookup's HTTP 429 error: a RateLimitError that keeps
// lookup's short text, which the dashboard shows in a narrow column.
type lookupLimit struct{ *RateLimitError }

func (lookupLimit) Error() string   { return "HTTP 429" }
func (e lookupLimit) Unwrap() error { return e.RateLimitError }

// Username returns the name of the account the session belongs to. Errors
// never include response bodies.
func Username(ctx context.Context, token string) (string, error) {
	var user struct{ Name string }
	if err := lookup(ctx, "https://users.roblox.com/v1/users/authenticated", token, &user); err != nil {
		return "", err
	}
	if user.Name == "" {
		return "", errors.New("missing name")
	}
	return user.Name, nil
}

// UsersAPI is Roblox's users service, the base AuthenticatedUser normally takes.
const UsersAPI = "https://users.roblox.com"

// ErrExpired means Roblox answered HTTP 401: the cookie is no longer valid.
var ErrExpired = errors.New("session expired")

// User is the account a session cookie belongs to.
type User struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// AuthenticatedUser returns the account behind token. base is UsersAPI, or an
// httptest URL in tests. Errors never contain the token.
func AuthenticatedUser(ctx context.Context, base, token string) (User, error) {
	var user User
	err := lookup(ctx, base+"/v1/users/authenticated", token, &user)
	if err != nil && err.Error() == "HTTP 401" {
		return User{}, ErrExpired
	}
	if err == nil && (user.ID <= 0 || user.Name == "") {
		err = errors.New("missing user")
	}
	return user, err
}

// PlaceName returns a place's display name as the given account sees it.
func PlaceName(ctx context.Context, token, placeID string) (string, error) {
	if _, err := PlaceURL(placeID); err != nil {
		return "", err
	}
	var places []struct{ Name string }
	if err := lookup(ctx, "https://games.roblox.com/v1/games/multiget-place-details?placeIds="+placeID, token, &places); err != nil {
		return "", fmt.Errorf("name unavailable, %w", err)
	}
	if len(places) == 0 || places[0].Name == "" {
		return "", errors.New("name unavailable")
	}
	return places[0].Name, nil
}
