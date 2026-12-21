package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseArgs(t *testing.T) {
	const vip = "https://www.roblox.com/share?code=abc&type=Server"

	cfg, err := parseArgs([]string{"--headed", "--vip-server-url", vip, "15532962292", "accounts.token"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.headed || cfg.byUser || cfg.id != "15532962292" || cfg.vipServerURL != vip || cfg.tokenFile != "accounts.token" {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	cfg, err = parseArgs([]string{"--vip-server-url=" + vip, "15532962292", "accounts.token"})
	if err != nil || cfg.vipServerURL != vip {
		t.Fatalf("unexpected result for = syntax: %+v, %v", cfg, err)
	}

	for _, bad := range [][]string{
		{"15532962292", vip, "accounts.token"},                      // old positional VIP arg rejected
		{"--vip-server-url", "", "15532962292", "accounts.token"},   // empty VIP URL
		{"--user", "--vip-server-url", vip, "42", "accounts.token"}, // mutually exclusive with --user
		{"--vip-server-url", vip, "0", "accounts.token"},            // invalid place ID
	} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("expected error for args %v", bad)
		}
	}
}

func TestTUIFlags(t *testing.T) {
	for _, flags := range [][]string{{"--tui"}, {"--stats", "--tui", "--user"}, {"--headed", "--tui"}, {"--tui", "--vip-server-url", "https://example.org"}} {
		cfg, err := parseArgs(append(flags, "123", "sessions.token"))
		if err != nil || !cfg.tui {
			t.Fatal(flags, cfg, err)
		}
	}
}

func TestDefaultDashboard(t *testing.T) {
	if cfg, err := parseArgs(nil); err != nil || !cfg.tui || cfg.id != "" || cfg.tokenFile == "" {
		t.Fatalf("bare brocli: %+v, %v", cfg, err)
	}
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

func TestFavoriteCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, args := range [][]string{{}, {"0"}, {"abc"}, {"123", "extra"}} {
		if err := run(t.Context(), append([]string{"--favorite"}, args...)); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	for _, id := range []string{"123", "456", "00123"} {
		if err := run(t.Context(), []string{"--favorite", id}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "brocli", "favorites.txt"))
	if err != nil || string(data) != "123\n456\n" {
		t.Fatalf("favorites = %q, %v", data, err)
	}
}
