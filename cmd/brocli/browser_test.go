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
