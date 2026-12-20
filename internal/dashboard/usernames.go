package dashboard

import (
	"context"
	"crypto/sha256"
	"roblox-cli/resolve"
	"sync"
)

type usernameResult struct {
	name, problem string
}

// expiredLookup reports whether the authenticated-user lookup answered HTTP 401.
func expiredLookup(result usernameResult) bool {
	return result.problem == "HTTP 401"
}

type usernameRequest struct {
	done   chan struct{}
	result usernameResult
}

// Both views read the same result. Keep successes for the lifetime of the
// dashboard and replace failed requests when the user retries.
type usernameCache struct {
	ctx     context.Context
	slots   chan struct{}
	mu      sync.Mutex
	entries map[[32]byte]*usernameRequest
	lookup  func(context.Context, string) (string, error)
}

func newUsernameCache(ctx context.Context) *usernameCache {
	return &usernameCache{ctx: ctx, slots: make(chan struct{}, 3), entries: make(map[[32]byte]*usernameRequest), lookup: resolve.Username}
}

func (c *usernameCache) current(key [32]byte) usernameResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	if req := c.entries[key]; req != nil {
		return req.result
	}
	return usernameResult{}
}

func (c *usernameCache) resolve(token string) usernameResult {
	key := sha256.Sum256([]byte(token))
	c.mu.Lock()
	if req := c.entries[key]; req != nil && req.result.problem == "" {
		c.mu.Unlock()
		<-req.done
		return req.result
	}
	req := &usernameRequest{done: make(chan struct{})}
	c.entries[key] = req
	c.mu.Unlock()

	result := usernameResult{}
	select {
	case c.slots <- struct{}{}:
		name, err := c.lookup(c.ctx, token)
		<-c.slots
		if err != nil {
			// resolve.Username only returns sanitized errors, never response bodies.
			result.problem = err.Error()
		} else if name == "" {
			result.problem = "missing name"
		} else {
			result.name = name
		}
	case <-c.ctx.Done():
		result.problem = "cancelled"
	}
	c.mu.Lock()
	req.result = result
	close(req.done)
	c.mu.Unlock()
	return result
}
