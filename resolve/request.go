package resolve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

type Resolver struct {
	token     string
	transport http.RoundTripper
	mu        sync.Mutex
	csrf      string // the last X-CSRF-Token Roblox handed out, sent with later requests
}

// NewWithToken uses an account's already loaded session value.
func NewWithToken(token string) *Resolver {
	return &Resolver{token: token}
}

func (r *Resolver) post(ctx context.Context, endpoint string, payload any) (map[string]any, error) {
	return r.request(ctx, http.MethodPost, endpoint, payload)
}

func (r *Resolver) get(ctx context.Context, endpoint string) (map[string]any, error) {
	return r.request(ctx, http.MethodGet, endpoint, nil)
}

func (r *Resolver) request(ctx context.Context, method, endpoint string, payload any) (map[string]any, error) {
	token := r.token
	if token == "" {
		return nil, errors.New("no Roblox session for this lookup")
	}
	var body []byte
	if payload != nil {
		var err error
		if body, err = json.Marshal(payload); err != nil {
			return nil, err
		}
	}
	r.mu.Lock()
	csrf := r.csrf
	r.mu.Unlock()
	client := http.Client{Transport: r.transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	for attempt := 0; attempt < 2; attempt++ {
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
		if err != nil {
			return nil, err
		}
		req.AddCookie(&http.Cookie{Name: ".ROBLOSECURITY", Value: token})
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "brocli/resolver")
		req.Header.Set("Referer", "https://www.roblox.com/")

		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", "https://www.roblox.com")
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		res, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("could not contact Roblox")
		}
		data, readErr := io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
		res.Body.Close()
		if readErr != nil || len(data) > 4<<20 {
			return nil, errors.New("could not read Roblox response or response exceeds 4 MiB")
		}
		if res.StatusCode == 403 && attempt == 0 && res.Header.Get("X-CSRF-Token") != "" {
			csrf = res.Header.Get("X-CSRF-Token")
			r.mu.Lock()
			r.csrf = csrf
			r.mu.Unlock()
			continue
		}
		if res.StatusCode == http.StatusTooManyRequests {
			return nil, &RateLimitError{Path: req.URL.Path, RetryAfter: retryAfter(res.Header.Get("Retry-After"), time.Now())}
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return nil, fmt.Errorf("Roblox returned HTTP %d for %s (check session, account access, and rate limits)", res.StatusCode, req.URL.Path)
		}
		return decodeObject(data)
	}
	return nil, errors.New("Roblox rejected the CSRF token")
}

func decodeObject(data []byte) (map[string]any, error) {
	var result map[string]any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber() // Preserve IDs beyond JavaScript's integer precision.
	if err := d.Decode(&result); err != nil || result == nil {
		return nil, errors.New("Roblox returned an invalid JSON object")
	}
	return result, nil
}

func textField(object map[string]any, names ...string) string {
	for _, name := range names {
		switch value := object[name].(type) {
		case string:
			if value != "" {
				return value
			}
		case json.Number:
			return value.String()
		}
	}
	return ""
}
