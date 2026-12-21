package dashboard

import (
	"context"
	"os"
	"path/filepath"
	"roblox-cli/internal/favorites"
	"strings"
	"testing"
	"time"
)

func TestDestinationPrompt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := newDestinationPrompt(t.Context(), nil, nil)
	typeKeys := func(keys string) {
		for _, key := range []byte(keys) {
			if p.key(key) {
				t.Fatal("unexpected launch")
			}
		}
	}
	if p.mode != favoriteMode {
		t.Fatal("favorites should open first")
	}
	view := p.view(80, 12)
	for _, label := range []string{"● Favorite games", "○ Join by username", "○ Join by place ID", "○ Join by user ID"} {
		var ok bool
		_, view, ok = strings.Cut(view, label)
		if !ok {
			t.Fatalf("missing or misplaced tab %q", label)
		}
	}
	typeKeys("\t")
	if p.mode != usernameMode || p.key('\n') {
		t.Fatal("expected empty username")
	}
	typeKeys("q_CD42x\x7f")
	if !p.key('\n') || !strings.Contains(p.view(56, 10), "Enter Username: q_CD42_") {
		t.Fatal("username input failed")
	}
	typeKeys("\x1b[C")
	if p.mode != placeMode || p.key('\n') || p.message == "" {
		t.Fatal("expected empty place ID")
	}
	typeKeys("123")
	if !p.key('\n') {
		t.Fatal("rejected place ID")
	}
	typeKeys("\x1b[C")
	if p.mode != playerMode || !p.key('\n') {
		t.Fatal("expected user ID")
	}
	typeKeys("\t")
	if p.mode != favoriteMode {
		t.Fatal("expected wrap to favorites")
	}
	typeKeys("\x1bOD")
	if p.mode != playerMode || p.id != "123" {
		t.Fatal("left arrow lost numeric input")
	}
	typeKeys("\x1b[D\x1b[D")
	if p.mode != usernameMode || p.username != "q_CD42" {
		t.Fatal("left wrap lost username")
	}
}

func TestFavoriteDestination(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	file := filepath.Join(home, "one.token")
	if err := os.WriteFile(file, []byte("test-account"), 0600); err != nil {
		t.Fatal(err)
	}
	lookup := func(ctx context.Context, token, id string) (string, error) {
		if token != "test-account" {
			t.Error("wrong account")
		}
		if id == "12345678" {
			return "", context.DeadlineExceeded
		}
		return "Friday Game", nil
	}
	p := newDestinationPrompt(t.Context(), []string{file}, lookup)
	p.id = "42"
	if p.key('\r') || !strings.Contains(p.view(80, 12), "brocli --favorite") {
		t.Fatal("empty favorites should show save instructions")
	}
	for _, id := range []string{"12345678", "98765432"} {
		if _, err := favorites.Add(id); err != nil {
			t.Fatal(err)
		}
	}
	p.key('\t')
	p.move(-1)
	if !strings.Contains(p.view(80, 12), "Loading...") {
		t.Fatal("missing loading state")
	}
	p.stopNames()
	p = newDestinationPrompt(t.Context(), []string{file}, lookup)
	defer p.stopNames()
	for range 2 {
		select {
		case result := <-p.results:
			p.names[result.index] = result.name
		case <-time.After(time.Second):
			t.Fatal("name lookup timed out")
		}
	}
	for _, key := range []byte("\x1b[B") {
		p.key(key)
	}
	view := p.view(80, 12)
	if !strings.Contains(view, "› Friday Game") || !strings.Contains(view, "Name unavailable") || strings.Contains(view, "12345678") || strings.Contains(view, "98765432") {
		t.Fatal(view)
	}
	if !p.key('\r') || p.id != "98765432" || p.mode != favoriteMode {
		t.Fatal("wrong destination")
	}
}
