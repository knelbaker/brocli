package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	cdplog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/chromedp"
)

// CheckGPU tests which graphics settings give Chromium a usable WebGPU
// device. Loopback provides a secure context without account credentials.
func CheckGPU(ctx context.Context, headed bool) error {
	if headed && runtime.GOOS != "darwin" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no display available. Try xvfb-run -a ./brocli --headed --check-gpu")
	}
	nodes, _ := filepath.Glob("/dev/dri/renderD*")
	for _, node := range nodes {
		f, err := os.OpenFile(node, os.O_RDWR, 0)
		if err != nil {
			fmt.Fprintln(os.Stderr, "GPU device access:", err)
			continue
		}
		f.Close()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "<!doctype html><title>WebGPU test</title>")
	}))
	defer server.Close()
	base := BaseOptions(headed)
	mode := os.Getenv("BROCLI_VULKAN_ANGLE")
	if headed {
		session := Session{Out: log.New(os.Stdout, "[headed] ", 0), Err: log.New(os.Stderr, "[headed] ", 0)}
		return session.testGPU(ctx, server.URL, GraphicsOptions(base, true, mode), mode == "swiftshader")
	}
	backends := []string{defaultHeadlessBackend, "1", "native", "surface", "0", "swiftshader"}
	if runtime.GOOS == "darwin" {
		backends = []string{"0", "swiftshader"}
	}
	if mode != "" {
		backends = []string{mode}
	}
	for _, backend := range backends {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		prefix := "[BROCLI_VULKAN_ANGLE=" + backend + "] "
		session := Session{Out: log.New(os.Stdout, prefix, 0), Err: log.New(os.Stderr, prefix, 0)}
		opts := GraphicsOptions(base, false, backend)
		if err := session.testGPU(ctx, server.URL, opts, backend == "swiftshader"); err != nil {
			session.Err.Println(err)
			continue
		}
		session.Out.Println("Device created. Use this setting for headless launches.")
		return nil
	}
	return errors.New("no tested headless configuration created a usable WebGPU device")
}

func (s Session) testGPU(parent context.Context, url string, opts []chromedp.ExecAllocatorOption, allowSoftware bool) (result error) {
	timeout, stop := context.WithTimeout(parent, 30*time.Second)
	defer stop()
	// Only record Chromium output during the token-free loopback test.
	var output bytes.Buffer
	defer func() {
		if result != nil {
			s.gpuWarnings(output.String())
		}
	}()
	opts = append(opts, chromedp.Flag("enable-logging", "stderr"), chromedp.CombinedOutput(&output))
	alloc, release := chromedp.NewExecAllocator(timeout, opts...)
	defer release()
	ctx, cancel := chromedp.NewContext(alloc)
	defer cancel()
	if _, err := chromedp.Run(ctx, chromedp.NavigateResponse(url)); err != nil {
		return fmt.Errorf("local GPU test failed: %w", err)
	}
	// Dawn warnings can reach DevTools without appearing on stderr.
	eventsCtx, stopEvents := context.WithCancel(ctx)
	entries := chromedp.Events(eventsCtx, cdplog.EntryAdded)
	console := make(chan string, 1)
	go func() {
		var messages strings.Builder
		for event, err := range entries {
			if err != nil {
				break
			}
			if event.Entry != nil && messages.Len() < 16384 {
				fmt.Fprintln(&messages, event.Entry.Text)
			}
		}
		console <- messages.String()
	}()
	err := s.checkWebGPU(ctx, allowSoftware)
	stopEvents()
	if warnings := <-console; err != nil {
		s.gpuWarnings(warnings)
		s.reportDawn(ctx)
	}
	return err
}

func (s Session) gpuWarnings(output string) {
	seen := make(map[string]bool)
	for _, line := range strings.Split(output, "\n") {
		if _, msg, ok := strings.Cut(line, "] "); ok {
			line = msg
		}
		lower := strings.ToLower(line)
		if seen[line] || strings.Contains(lower, "://") {
			continue
		}
		for _, keyword := range []string{"vulkan", "vk_", "dawn", "webgpu", "/dev/dri/", "adapter", "egl_", "dmabuf", "dma_buf"} {
			if strings.Contains(lower, keyword) {
				s.Err.Printf("Chromium: %.400s\n", line)
				seen[line] = true
				if len(seen) >= 8 {
					return
				}
				break
			}
		}
	}
}

// Only read adapter headings from the diagnostic browser. The full GPU
// page can contain the browser command line and local paths.
func (s Session) reportDawn(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if err := chromedp.Do(ctx, chromedp.Navigate("chrome://gpu/")); err != nil {
		s.Err.Println("Chromium GPU report unavailable")
		return
	}
	const report = `(async () => {
 for (let i = 0; i < 30; i++) {
 const view = document.querySelector("info-view");
 const info = view?.browserBridge?.gpuInfo?.dawnInfo;
 const lines = info?.length ? info : Array.from(view?.shadowRoot?.querySelectorAll("h3") || [], h => h.textContent.trim());
 const names = lines.filter(s => /^<[^<>]+>/.test(s) && !s.includes("://"));
 if (names.length) return [...new Set(names)].slice(0,12).join(" | ");
 await new Promise(resolve => setTimeout(resolve, 100));
 }
 return "";
 })()`
	adapters, err := chromedp.Run(ctx, chromedp.Evaluate[string](report, chromedp.EvalAwaitPromise))
	if err != nil || adapters == "" {
		s.Err.Println("Dawn adapter list unavailable")
		return
	}
	s.Err.Printf("Dawn adapters: %.1200s", adapters)
}
