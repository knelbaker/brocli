// Package favorites stores Roblox place IDs in the brocli config directory.
package favorites

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"roblox-cli/resolve"
)

func path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "brocli", "favorites.txt"), nil
}

func Load() ([]string, error) {
	file, err := path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	seen := make(map[string]bool)
	for i, line := range strings.Split(string(data), "\n") {
		id := strings.TrimSpace(line)
		if id == "" {
			continue
		}
		if _, err := resolve.PlaceURL(id); err != nil {
			return nil, fmt.Errorf("favorites.txt line %d: %w", i+1, err)
		}
		id = strings.TrimLeft(id, "0")
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return ids, nil
}

func Add(id string) (bool, error) {
	if _, err := resolve.PlaceURL(id); err != nil {
		return false, err
	}
	id = strings.TrimLeft(id, "0")
	ids, err := Load()
	if err != nil {
		return false, err
	}
	if slices.Contains(ids, id) {
		return false, nil
	}
	file, err := path()
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return false, err
	}
	data := strings.Join(append(ids, id), "\n") + "\n"
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		return false, err
	}
	return true, nil
}
