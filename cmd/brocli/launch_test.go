package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/browser"
	"strings"
	"testing"
	"testing/synctest"
)

func TestLowPowerDefault(t *testing.T) {
	for _, tc := range []struct {
		flags []string
		want  bool
	}{
		{nil, true},
		{[]string{"--user"}, true},
		{[]string{"--headed"}, false},
		{[]string{"--full-speed"}, false},
	} {
		cfg, err := parseArgs(append(tc.flags, "123", "accounts.token"))
		if err != nil || cfg.lowPower != tc.want {
			t.Errorf("%v: lowPower = %v, err = %v", tc.flags, cfg.lowPower, err)
		}
	}
}

func TestStartupSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan struct{}, 20)
		proceed := make(chan bool)
		done := make(chan error, 1)
		go func() {
			done <- launchAll(ctx, make([]accounts.Account, 20), func(ctx context.Context, _ string, _ browser.Session, ready func()) error {
				started <- struct{}{}
				select {
				case success := <-proceed:
					if !success {
						return errors.New("startup failed")
					}
					ready()
					<-ctx.Done()
				case <-ctx.Done():
				}
				return nil
			})
		}()
		for want := 2; want <= 4; want++ {
			synctest.Wait()
			if len(started) != want {
				t.Fatalf("started %d, want %d", len(started), want)
			}
			if want < 4 {
				proceed <- (want == 2)
			}
		}
		cancel()
		if err := <-done; err == nil || err.Error() != "1 of 20 browser sessions failed" || len(started) != 4 {
			t.Fatalf("started %d, err = %v", len(started), err)
		}
	})
}

func TestOpenConsoleLog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	for _, tc := range []struct{ name, place, file, header string }{
		{"guildlights.token", "3016661674", "guildlights.log", "place 3016661674"},
		{"../we ird/name.token", "", "_we_ird_name.log", "no place ID"},
		{"", "1", "account.log", "place 1"},
	} {
		f, err := openConsoleLog(dir, tc.name, tc.place)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString("line\n")
		f.Close()
		data, err := os.ReadFile(filepath.Join(dir, tc.file))
		if err != nil {
			t.Fatalf("%q: %v", tc.name, err)
		}
		if !strings.Contains(string(data), "=== session started") || !strings.Contains(string(data), tc.header) {
			t.Errorf("%q: header missing in %q", tc.name, data)
		}
	}
	// A second session appends to the same account's file.
	f, _ := openConsoleLog(dir, "guildlights.token", "2")
	f.Close()
	data, _ := os.ReadFile(filepath.Join(dir, "guildlights.log"))
	if strings.Count(string(data), "=== session started") != 2 {
		t.Fatalf("not appended: %q", data)
	}
}

// Each account's action log sits beside its console log, only when --logs
// names a directory.
func TestActionLog(t *testing.T) {
	if actionLog("") != nil {
		t.Fatal(`--logs "" should turn the action log off`)
	}
	dir := filepath.Join(t.TempDir(), "logs")
	for _, tc := range []struct{ name, file string }{
		{"guildlights.token", "guildlights.action.log"},
		{"../we ird/name.token", "_we_ird_name.action.log"},
		{"", "account.action.log"},
	} {
		for range 2 {
			f, err := actionLog(dir)(tc.name)
			if err != nil {
				t.Fatal(err)
			}
			f.Write([]byte("line\n"))
			f.Close()
		}
		path := filepath.Join(dir, tc.file)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%q: %v", tc.name, err)
		}
		if string(data) != "line\nline\n" {
			t.Errorf("%q: not appended: %q", tc.name, data)
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Errorf("%q: mode %v", tc.name, info.Mode())
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 3 {
		t.Fatalf("wrote %d files, want 3", len(entries))
	}
}
