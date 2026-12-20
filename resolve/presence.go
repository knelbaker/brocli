package resolve

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

const presenceEndpoint = "https://presence.roblox.com/v1/presence/users"

// RateLimitError is returned for HTTP 429. RetryAfter is the parsed
// Retry-After header, or zero when Roblox sent none.
type RateLimitError struct {
	Path       string
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("Roblox returned HTTP 429 for %s (check session, account access, and rate limits)", e.Path)
}

// Retry-After is either delay seconds or an HTTP date.
func retryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}

// Presence reports whether userID is in a game, asked with the resolver's own
// session. userPresenceType 2 means in game.
func (r *Resolver) Presence(ctx context.Context, userID int64) (bool, error) {
	if userID <= 0 {
		return false, errors.New("user ID must be positive")
	}
	payload, err := r.post(ctx, presenceEndpoint, map[string]any{"userIds": []int64{userID}})
	if err != nil {
		return false, err
	}
	id := strconv.FormatInt(userID, 10)
	presences, _ := payload["userPresences"].([]any)
	for _, entry := range presences {
		if item, ok := entry.(map[string]any); ok && textField(item, "userId") == id {
			return textField(item, "userPresenceType") == "2", nil
		}
	}
	return false, errors.New("Roblox returned no presence for that player")
}
