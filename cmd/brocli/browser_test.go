package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestBrowserGraphicsFlags(t *testing.T) {
	t.Setenv("DISPLAY", ":99") // Satisfy VisibleWindow for the argument-recording stub.

	dir := t.TempDir()
	browser := filepath.Join(dir, "chromium")
	args := filepath.Join(dir, "args")
	t.Setenv("ARGS_FILE", args)
	if err := os.WriteFile(browser, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_FILE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"", "0", "1", "native", "surface", "interop", "gles", "swiftshader"} {

		for _, setting := range []string{"", "0", "1"} {
			t.Setenv("BROCLI_UNSAFE_WEBGPU", setting)
			for _, headed := range []bool{true, false} {
				opts := append(graphicsOptions(baseOptions(headed), headed, backend), chromedp.ExecPath(browser))
				alloc, release := chromedp.NewExecAllocator(context.Background(), opts...)
				ctx, cancel := chromedp.NewContext(alloc)
				// The stub exits after recording arguments, before the DevTools handshake.
				launchErr := chromedp.Do(ctx)
				cancel()
				release()
				data, err := os.ReadFile(args)
				if err != nil {
					t.Fatalf("%v (launch: %v)", err, launchErr)
				}
				flags := string(data)
				effectiveBackend := backend
				if effectiveBackend == "" && runtime.GOOS == "darwin" {
					effectiveBackend = "0"
				}
				vulkan := effectiveBackend != "0" && effectiveBackend != "swiftshader"
				if strings.Contains(flags, "--use-angle=vulkan\n") != vulkan {
					t.Errorf("unexpected Vulkan ANGLE selection for %q: %s", backend, flags)
				}
				gles := !headed && (effectiveBackend == "" || effectiveBackend == "gles")
				for flag, want := range map[string]bool{
					"--use-webgpu-adapter=opengles":                                                     gles,
					"--force-webgpu-compat":                                                             gles,
					"--enable-features=NetworkService,NetworkServiceInProcess,Vulkan":                   !headed && vulkan && backend != "interop" && !gles,
					"--enable-features=NetworkService,NetworkServiceInProcess,ForceEnableWebGpuInterop": !headed && backend == "interop",
					"--disable-vulkan-surface":                                                          !headed && vulkan && backend != "interop" && !gles && backend != "surface",
					"--use-vulkan=native":                                                               !headed && backend == "native",
				} {
					if strings.Contains(flags, flag+"\n") != want {
						t.Errorf("unexpected %s for headed=%v backend=%q: %s", flag, headed, backend, flags)
					}
				}
				for _, flag := range []string{"--use-gl=angle", "--use-angle=swiftshader", "--use-vulkan=swiftshader", "--enable-features=Vulkan"} {
					if strings.Contains(flags, flag+"\n") != (backend == "swiftshader") {
						t.Errorf("unexpected %s setting for %q: %s", flag, backend, flags)
					}
				}
				if strings.Contains(flags, "--headless") == headed || strings.Contains(flags, "--enable-unsafe-webgpu") != (setting != "0") {
					t.Errorf("unexpected flags for headed=%v WebGPU=%q: %s", headed, setting, flags)
				}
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
