package browser

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// launchFlags returns the command line GraphicsOptions gives a stub browser.
func launchFlags(t *testing.T, headed bool, backend string) string {
	t.Helper()
	t.Setenv("DISPLAY", ":99") // Satisfy VisibleWindow for the argument-recording stub.
	dir := t.TempDir()
	browser := filepath.Join(dir, "chromium")
	args := filepath.Join(dir, "args")
	t.Setenv("ARGS_FILE", args)
	if err := os.WriteFile(browser, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_FILE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	opts := append(GraphicsOptions(BaseOptions(headed), headed, backend), chromedp.ExecPath(browser))
	alloc, release := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancel := chromedp.NewContext(alloc)
	launchErr := chromedp.Do(ctx)
	cancel()
	release()
	data, err := os.ReadFile(args)
	if err != nil {
		t.Fatalf("%v (launch: %v)", err, launchErr)
	}
	return string(data)
}

func TestHeadedExplicitBackend(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS lets Chromium choose the backend")
	}
	flags := launchFlags(t, true, "gles")
	for _, want := range []string{"--use-angle=vulkan\n", "--use-webgpu-adapter=opengles\n", "--force-webgpu-compat\n"} {
		if !strings.Contains(flags, want) {
			t.Fatalf("headed gles lacks %q: %s", want, flags)
		}
	}
	// Unset: a visible window keeps Vulkan ANGLE and nothing else.
	flags = launchFlags(t, true, "")
	if !strings.Contains(flags, "--use-angle=vulkan\n") || strings.Contains(flags, "--headless") {
		t.Fatal(flags)
	}
	for _, flag := range []string{"--use-webgpu-adapter", "--force-webgpu-compat", "--enable-features=NetworkService,NetworkServiceInProcess,Vulkan\n", "--enable-features=NetworkService,NetworkServiceInProcess,ForceEnableWebGpuInterop\n", "--disable-vulkan-surface", "--use-vulkan"} {
		if strings.Contains(flags, flag) {
			t.Fatalf("headed unset gained %s: %s", flag, flags)
		}
	}
}
