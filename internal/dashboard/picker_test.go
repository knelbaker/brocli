package dashboard

import (
	"context"
	"os"
	"path/filepath"
	"roblox-cli/internal/browser"
	"strings"
	"testing"
)

func saveFixture(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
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
	d := New(nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer func() { cancel(); d.sessions.Wait() }()
	launch := func(ctx context.Context, token string, logs browser.Session, ready func()) error {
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
