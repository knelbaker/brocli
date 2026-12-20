package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultDashboard(t *testing.T) {
	for _, args := range [][]string{{"123"}, {"--user", "123"}, {"123", "demo.token"}, {"--tui", "123", "demo.tokens"}, {"--stats", "--tui", "123", "demo.tokens"}} {
		cfg, err := parseArgs(args)
		if err != nil || !cfg.tui || cfg.tokenFile == "" {
			t.Fatal(args, cfg, err)
		}
	}
	for _, flag := range []string{"--no-tui", "--stats", "--tui=false", "--print-url"} {
		cfg, err := parseArgs([]string{flag, "123", "demo.tokens"})
		if err != nil || cfg.tui {
			t.Fatal(flag, cfg, err)
		}
		if _, err := parseArgs([]string{flag, "123"}); err == nil {
			t.Fatal("missing file accepted")
		}
	}
}

func saveFixture(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGroupFiles(t *testing.T) {
	dir := t.TempDir()
	saveFixture(t, dir, "one.token", "\ufeffsecret-one\r\n")
	other := saveFixture(t, t.TempDir(), "two accounts.token", "secret-two")
	list := saveFixture(t, dir, "all.tokens", "\ufeff# group\r\n\none.token\n"+other+"\n./one.token\n")
	accounts, err := loadAccounts(list)
	if err != nil || len(accounts) != 2 || accounts[0].token != "secret-one" || accounts[1].token != "secret-two" || accounts[0].line != 3 {
		t.Fatal("bad group", err)
	}
	saveFixture(t, dir, "bad.token", "first\nsecond")
	for _, data := range []string{"", "secret-value", "all.tokens", "missing.token", "bad.token", "one.token\nsecret-value"} {
		path := saveFixture(t, dir, "bad.tokens", data)
		if got, err := loadAccounts(path); err == nil || len(got) > 0 || strings.Contains(err.Error(), "secret-value") {
			t.Fatal("invalid group was accepted or leaked a token")
		}
	}
}

func TestPicker(t *testing.T) {
	dir := t.TempDir()
	saveFixture(t, dir, "a.token", "private-one")
	saveFixture(t, dir, "b.tokens", "a.token")
	saveFixture(t, dir, "ignore.txt", "private-two")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	p := filePicker{}
	p.open(dir)
	frame := p.view(56, 10)
	if len(p.entries) != 3 || !strings.Contains(frame, "Space mark") || !strings.Contains(frame, "b.tokens") || strings.Contains(frame, "private") {
		t.Fatal(frame)
	}
	for range []string{"a.token", "b.tokens"} {
		if len(p.key(' ')) != 0 {
			t.Fatal("Space should only mark an entry")
		}
		p.key('j')
	}
	paths := p.key('\n')
	if len(paths) != 2 || paths[0] != filepath.Join(dir, "a.token") || paths[1] != filepath.Join(dir, "b.tokens") {
		t.Fatal(paths)
	}
	p.key('r')
	p.key('G')
	p.key('\r')
	if p.dir != filepath.Join(dir, "sub") || len(p.key('s')) != 0 {
		t.Fatal(p.dir)
	}
	p.key(127)
	if p.dir != dir {
		t.Fatal(p.dir)
	}
}

func TestSpawnOverlappingGroups(t *testing.T) {
	dir := t.TempDir()
	one := saveFixture(t, dir, "one.token", "private-first")
	saveFixture(t, dir, "two.token", "private-second")
	group := saveFixture(t, dir, "team.tokens", "one.token\ntwo.token")
	d := newDashboard(nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer func() { cancel(); d.sessions.Wait() }()
	launch := func(ctx context.Context, token string, logs sessionLog, ready func()) error {
		ready()
		<-ctx.Done()
		return ctx.Err()
	}
	for _, tc := range []struct {
		path          string
		first, starts int
	}{{one, 0, 1}, {group, 1, 1}, {group, 0, 0}} {
		first, n, err := d.spawn(ctx, tc.path, launch)
		if err != nil || first != tc.first || n != tc.starts {
			t.Fatal(first, n, err)
		}
	}
	rows := d.snapshot()
	if len(rows) != 2 || rows[0].name != "one.token" || rows[1].name != "two.token" {
		t.Fatal(rows)
	}
	d.stop(0)
	d.stop(1)
	d.sessions.Wait()
	if _, n, err := d.spawn(ctx, group, launch); err != nil || n != 2 || len(d.snapshot()) != 2 {
		t.Fatal(n, err)
	}
}
