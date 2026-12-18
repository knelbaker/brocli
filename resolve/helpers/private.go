package helpers

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

type privateLinkInfo struct {
	PlaceID, ShareCode, PrivateServerLinkCode string
}

var decimalID = regexp.MustCompile(`^[0-9]+$`)

func parsePrivateLink(link string) (*privateLinkInfo, error) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" ||
		(u.Hostname() != "www.roblox.com" && u.Hostname() != "roblox.com" && u.Hostname() != "web.roblox.com") {
		return nil, errors.New("expected an HTTPS Roblox private-server invite URL")
	}
	info := &privateLinkInfo{}
	if strings.TrimRight(u.Path, "/") == "/share" && u.Query().Get("type") == "Server" {
		info.ShareCode = u.Query().Get("code")
		if info.ShareCode != "" && len(info.ShareCode) <= 256 {
			return info, nil
		}
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) >= 2 && parts[0] == "games" && decimalID.MatchString(parts[1]) && strings.Trim(parts[1], "0") != "" {
		info.PlaceID = parts[1]
		info.PrivateServerLinkCode = u.Query().Get("privateServerLinkCode")
		if info.PrivateServerLinkCode != "" && len(info.PrivateServerLinkCode) <= 256 {
			return info, nil
		}
	}
	return nil, errors.New("expected /share?code=...&type=Server or /games/<placeId>?privateServerLinkCode=...")
}

func (r *Resolver) Game(ctx context.Context, placeID, link string) (string, error) {
	base, err := PlaceURL(placeID)
	if err != nil || link == "" {
		return base, err
	}
	info, err := parsePrivateLink(link)
	if err != nil {
		return "", err
	}
	if info.ShareCode != "" {
		payload, err := r.post(ctx, "https://apis.roblox.com/sharelinks/v1/resolve-link", map[string]string{"linkId": info.ShareCode, "linkType": "Server"})
		if err != nil {
			return "", err
		}
		// The first-party endpoint has used several envelope shapes.
		fields := payload
		for _, name := range []string{"privateServerInviteData", "linkData", "data"} {
			if nested, ok := fields[name].(map[string]any); ok {
				fields = nested
			}
		}
		info.PlaceID = textField(fields, "placeId")
		info.PrivateServerLinkCode = textField(fields, "linkCode", "privateServerLinkCode")

		if status := textField(fields, "status"); status != "" && status != "Valid" {
			return "", errors.New("Roblox rejected this invite")
		}
	}
	if info.PlaceID == "" || info.PrivateServerLinkCode == "" {
		return "", errors.New("Roblox did not return a usable invite")
	}
	if info.PlaceID != placeID {
		return "", errors.New("invite belongs to a different place")
	}
	return base + "&privateServerLinkCode=" + url.QueryEscape(info.PrivateServerLinkCode), nil
}
