package main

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

func loadAccounts(path string) ([]account, error) {
	file, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	switch filepath.Ext(path) {
	case ".tokens":
		return readGroup(file, filepath.Dir(path))
	case ".token":
		rows, err := readAccounts(file)
		if err != nil {
			return nil, err
		}
		if len(rows) != 1 {
			return nil, errors.New("use one account per .token file and list files in a .tokens group")
		}
		rows[0].source = filepath.Clean(path)
		return rows, nil
	default:
		// Explicit legacy paths may still contain a raw token per line.
		return readAccounts(file)
	}
}

// Read and validate the entire group before starting any of its sessions.
// Report list line numbers without echoing possibly sensitive input.
func readGroup(file *os.File, dir string) ([]account, error) {
	scanner := bufio.NewScanner(file)
	var accounts []account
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
		rows, err := loadAccounts(path)
		if err != nil {
			return nil, fmt.Errorf("group line %d: %w", line, err)
		}
		a := rows[0]
		if seen[a.token] {
			continue
		}
		seen[a.token] = true
		a.line = line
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

type account struct {
	line          int
	token, source string
}

func readAccounts(r io.Reader) ([]account, error) {
	var accounts []account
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
		accounts = append(accounts, account{line: line, token: value})
	}
	if scanner.Err() != nil {
		return nil, fmt.Errorf("cannot read line %d or token too long", line+1)
	}
	if len(accounts) == 0 {
		return nil, errors.New("token file contains no accounts")
	}
	return accounts, nil
}
