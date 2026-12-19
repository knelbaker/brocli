package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestSwiftShaderLaunch(t *testing.T) {
	t.Setenv("BROCLI_VULKAN_ANGLE", "")

	dir := t.TempDir()
	browser := filepath.Join(dir, "chromium")
	args := filepath.Join(dir, "args")
	t.Setenv("ARGS_FILE", args)
	if err := os.WriteFile(browser, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_FILE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{"", "0", "1"} {
		t.Setenv("BROCLI_UNSAFE_WEBGPU", setting)
		for _, headed := range []bool{true, false} {
			opts := append(browserOptions(headed), chromedp.ExecPath(browser))
			alloc, release := chromedp.NewExecAllocator(context.Background(), opts...)
			ctx, cancel := chromedp.NewContext(alloc)
			// The stub exits after recording arguments, before the DevTools handshake.
			_ = chromedp.Do(ctx)
			cancel()
			release()
			data, err := os.ReadFile(args)
			if err != nil {
				t.Fatal(err)
			}
			flags := string(data)
			for _, flag := range []string{"--use-gl=angle", "--use-angle=swiftshader", "--use-vulkan=swiftshader", "--enable-features=Vulkan"} {
				if !strings.Contains(flags, flag+"\n") {
					t.Errorf("missing %s in %s", flag, flags)
				}
			}
			if strings.Contains(flags, "--headless") == headed || strings.Contains(flags, "--enable-unsafe-webgpu") != (setting != "0") {
				t.Errorf("unexpected flags for headed=%v WebGPU=%q: %s", headed, setting, flags)
			}
		}
	}
}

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
