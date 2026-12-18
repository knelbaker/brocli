package helpers

import (
	"context"
	"errors"
	"net/url"
	"strconv"
)

func (r *Resolver) User(ctx context.Context, target string) (string, error) {
	id, err := strconv.ParseUint(target, 10, 64)
	if err != nil || id == 0 {
		return "", errors.New("user ID must be a positive decimal number")
	}
	payload, err := r.post(ctx, "https://presence.roblox.com/v1/presence/users", map[string]any{"userIds": []uint64{id}})
	if err != nil {
		return "", err
	}
	presences, _ := payload["userPresences"].([]any)
	for _, entry := range presences {
		item, ok := entry.(map[string]any)
		if !ok || textField(item, "userId") != strconv.FormatUint(id, 10) {
			continue
		}
		if textField(item, "userPresenceType") != "2" {
			return "", errors.New("Roblox does not show this player in a game")
		}
		base, err := PlaceURL(textField(item, "placeId"))
		job := textField(item, "gameId")
		if err != nil || job == "" {
			return "", errors.New("Roblox did not share this player's place and server")
		}
		return base + "&gameInstanceId=" + url.QueryEscape(job), nil
	}
	return "", errors.New("Roblox returned no presence for that player")
}
