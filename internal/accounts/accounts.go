// Package accounts reads Roblox session files: a .token file holds one raw
// .ROBLOSECURITY value, and a .tokens file lists .token paths to launch as a
// group.
package accounts

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func openRegular(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("expected a readable file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open account file")
	}
	return f, nil
}

// Load reads a .token file, a .tokens group, or a legacy file with one raw
// token per line. A group is validated in full before anything is returned.
func Load(path string) ([]Account, error) {
	file, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	switch filepath.Ext(path) {
	case ".tokens":
		return readGroup(file, filepath.Dir(path))
	case ".token":
		rows, err := read(file)
		if err != nil {
			return nil, err
		}
		if len(rows) != 1 {
			return nil, errors.New("use one account per .token file and list files in a .tokens group")
		}
		rows[0].Source = filepath.Clean(path)
		return rows, nil
	default:
		// Explicit legacy paths may still contain a raw token per line.
		return read(file)
	}
}

// Read and validate the entire group before starting any of its sessions.
// Report list line numbers without echoing possibly sensitive input.
func readGroup(file *os.File, dir string) ([]Account, error) {
	scanner := bufio.NewScanner(file)
	var accounts []Account
	seen := make(map[string]bool)
	for line := 1; scanner.Scan(); line++ {
		path := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if path == "" || strings.HasPrefix(path, "#") {
			continue
		}
		if filepath.Ext(path) != ".token" {
			return nil, fmt.Errorf("group line %d: expected a .token path", line)
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		rows, err := Load(path)
		if err != nil {
			return nil, fmt.Errorf("group line %d: %w", line, err)
		}
		a := rows[0]
		if seen[a.Token] {
			continue
		}
		seen[a.Token] = true
		a.Line = line
		accounts = append(accounts, a)
	}
	if scanner.Err() != nil {
		return nil, errors.New("cannot read group or path too long")
	}
	if len(accounts) == 0 {
		return nil, errors.New("group has no .token files")
	}
	return accounts, nil
}

// Account is one Roblox session. Line is its position in the file that listed
// it, and Source is the .token file it came from, when there was one.
type Account struct {
	Line          int
	Token, Source string
}

// Label is the account's file name, or "" for a legacy raw-token line.
func (a Account) Label() string {
	if a.Source == "" {
		return ""
	}
	return filepath.Base(a.Source)
}

// Read parses raw .ROBLOSECURITY values, one per line, the way Load reads a
// .token file.
func Read(r io.Reader) ([]Account, error) {
	return read(r)
}

func read(r io.Reader) ([]Account, error) {
	var accounts []Account
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4102), 4102) // Allow a BOM and CRLF around a 4096-byte token.
	line := 0
	for scanner.Scan() {
		line++
		value := scanner.Text()
		if line == 1 {
			value = strings.TrimPrefix(value, "\ufeff")
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		cookie := http.Cookie{Name: ".ROBLOSECURITY", Value: value}
		if len(value) > 4096 || strings.HasPrefix(value, ".ROBLOSECURITY=") || strings.Contains(value, " ") || cookie.Valid() != nil {
			return nil, fmt.Errorf("line %d: expected a raw .ROBLOSECURITY value of at most 4096 bytes", line)
		}
		accounts = append(accounts, Account{Line: line, Token: value})
	}
	if scanner.Err() != nil {
		return nil, fmt.Errorf("cannot read line %d or token too long", line+1)
	}
	if len(accounts) == 0 {
		return nil, errors.New("token file contains no accounts")
	}
	return accounts, nil
}
