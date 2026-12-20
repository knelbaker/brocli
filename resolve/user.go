package resolve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
)

// WebPlayJoinID returns the wasmJoinId token that www.roblox.com adds when it
// hands a launch off to Web Play. play.roblox.com/games/start checks it against
// the signed-in account and otherwise redirects to a www URL that returns 404.
// Format: "3f" (scheme v1) + the first 16 hex digits of
// SHA-256("wasm-hash-v1:<signed-in user ID>").
func WebPlayJoinID(viewerID uint64) string {
	sum := sha256.Sum256([]byte("wasm-hash-v1:" + strconv.FormatUint(viewerID, 10)))
	return "3f" + hex.EncodeToString(sum[:])[:16]
}

// FollowURL builds a Web Play URL that asks Roblox to place the signed-in
// account (viewerID) in the server where targetID is playing. WasmPlayer.js
// sends the userId to the join service (FFlagWebClientDeepLinkLaunchParams), so
// Roblox applies its own follow routing and privacy rules.
func FollowURL(targetID, viewerID uint64) string {
	q := url.Values{}
	q.Set("userId", strconv.FormatUint(targetID, 10))
	q.Set("wasmJoinId", WebPlayJoinID(viewerID))
	return "https://play.roblox.com/games/start?" + q.Encode()
}

// User resolves a Web Play URL that follows the player with the given user ID.
func (r *Resolver) User(ctx context.Context, target string) (string, error) {
	id, err := strconv.ParseUint(target, 10, 64)
	if err != nil || id == 0 {
		return "", errors.New("user ID must be a positive decimal number")
	}
	me, err := r.get(ctx, "https://users.roblox.com/v1/users/authenticated")
	if err != nil {
		return "", err
	}
	viewer, err := strconv.ParseUint(textField(me, "id"), 10, 64)
	if err != nil || viewer == 0 {
		return "", errors.New("Roblox did not return the signed-in account's user ID")
	}
	return FollowURL(id, viewer), nil
}
