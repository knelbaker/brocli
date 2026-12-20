package resolve

import (
	"errors"
	"strconv"
)

func PlaceURL(place string) (string, error) {
	id, err := strconv.ParseUint(place, 10, 64)
	if err != nil || id == 0 {
		return "", errors.New("place ID must be a positive decimal number")
	}
	return "https://play.roblox.com/games/start?placeId=" + place, nil
}
