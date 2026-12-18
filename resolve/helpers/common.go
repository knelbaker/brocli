package helpers

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strconv"
)

func PlaceURL(place string) (string, error) {
	id, err := strconv.ParseUint(place, 10, 64)
	if err != nil || id == 0 {
		return "", errors.New("place ID must be a positive decimal number")
	}
	return "https://play.roblox.com/games/start?placeId=" + place, nil
}

func ReadToken(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot open token file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 {
		return "", errors.New("cannot read token file or file exceeds 4096 bytes")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	token := bytes.TrimSpace(data)
	if len(token) == 0 || bytes.ContainsAny(token, ";\r\n\t ") || bytes.HasPrefix(token, []byte(".ROBLOSECURITY=")) {
		return "", errors.New("file must contain only the raw .ROBLOSECURITY value")
	}
	return string(token), nil
}
