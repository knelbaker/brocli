package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Only send the session cookie to the two fixed Roblox endpoints below.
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
	resp, err := detailsClient.Do(req)
	if err != nil {
		return errors.New("request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(result); err != nil {
		return errors.New("unexpected response")
	}
	return nil
}

func lookupUsername(ctx context.Context, token string) (string, error) {
	var user struct{ Name string }
	if err := lookup(ctx, "https://users.roblox.com/v1/users/authenticated", token, &user); err != nil {
		return "", err
	}
	if user.Name == "" {
		return "", errors.New("missing name")
	}
	return user.Name, nil
}

func (logs sessionLog) printDetails(ctx context.Context, token, placeID string) {
	// Interactive sessions resolve names independently, before browser startup.
	if logs.row == nil {
		if name, err := lookupUsername(ctx, token); err != nil {
			logs.out.Printf("Username: unavailable (%v)\n", err)
		} else {
			logs.out.Printf("Username: %q\n", name)
		}
	}
	if placeID == "" {
		return
	}
	var places []struct{ Name string }
	err := lookup(ctx, "https://games.roblox.com/v1/games/multiget-place-details?placeIds="+placeID, token, &places)
	if err != nil {
		logs.out.Printf("Requested place: %s (name unavailable, %v)\n", placeID, err)
	} else if len(places) == 0 || places[0].Name == "" {
		logs.out.Printf("Requested place: %s (name unavailable)\n", placeID)
	} else {
		logs.row.setPlace(placeID, places[0].Name)
		logs.out.Printf("Requested place: %q (%s)\n", places[0].Name, placeID)
	}
}
