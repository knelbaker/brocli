package browser

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// Run with BROCLI_TEST_CHROME set to the browser executable. Only a local
// page is used.
func TestWatchBrowser(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<body style="margin:0"><canvas width="960" height="540"></canvas>`)
	}))
	defer server.Close()
	parent, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	opts := append(GraphicsOptions(LowPowerOptions(BaseOptions(false)), false, "swiftshader"), chromedp.ExecPath(path))
	var pool Pool
	ctx, closeWindow, err := pool.Open(parent, parent, "swiftshader", opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeWindow()
	// A second account in the same browser must keep its viewport.
	other, closeOther, err := pool.Open(parent, parent, "swiftshader", opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOther()
	for _, c := range []context.Context{ctx, other} {
		if err := ConfigureLowPower(c); err != nil {
			t.Fatal(err)
		}
		if err := chromedp.Do(c, chromedp.Navigate(server.URL)); err != nil {
			t.Fatal(err)
		}
	}
	// Apply the frame cap to this local page, already past its first minute.
	script := strings.Replace(limitFrames, "https://play.roblox.com", server.URL, 1)
	script = strings.Replace(script, "60000", "0", 1)
	script += `
	window.paints=0;
	let canvas=document.querySelector("canvas").getContext("2d");
	function paint(t){paints++;canvas.fillStyle="rgb("+Math.floor(t/10)%255+",0,0)";canvas.fillRect(0,0,960,540);requestAnimationFrame(paint)}
	requestAnimationFrame(paint);
	window.dispatchEvent(new Event("load"));`
	if _, err := chromedp.Run(ctx, chromedp.Evaluate[any](script)); err != nil {
		t.Fatal(err)
	}
	width := func(c context.Context) int {
		t.Helper()
		v, err := chromedp.Run(c, chromedp.Evaluate[int]("innerWidth"))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	rate := func() float64 {
		t.Helper()
		before, err := chromedp.Run(ctx, chromedp.Evaluate[int]("paints"))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		after, err := chromedp.Run(ctx, chromedp.Evaluate[int]("paints"))
		if err != nil {
			t.Fatal(err)
		}
		return float64(after-before) / 2
	}
	if fps := rate(); fps > 3 {
		t.Fatalf("capped page runs at %.1f FPS", fps)
	}

	// Watch the way the dashboard does: capture until watch ends, then wait
	// for the session to be restored.
	watch, stopWatch := context.WithCancel(ctx)
	var mu sync.Mutex
	var latest []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		StreamSession(ctx, watch, func(frame []byte) {
			mu.Lock()
			defer mu.Unlock()
			latest = frame
		})
	}()
	halt := sync.OnceFunc(func() {
		stopWatch()
		<-done
	})
	defer halt()
	// The viewport changes in the background once watching starts.
	deadline := time.Now().Add(10 * time.Second)
	for width(ctx) != 960 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := width(ctx); got != 960 {
		t.Fatalf("watched viewport width %d", got)
	}
	if got := width(other); got != 320 {
		t.Fatalf("other window width %d", got)
	}
	fps := rate()
	t.Logf("watched page %.1f FPS", fps)
	if fps < 8 || fps > 16 {
		t.Fatalf("watched page runs at %.1f FPS", fps)
	}
	mu.Lock()
	frame := latest
	mu.Unlock()
	if frame == nil {
		t.Fatal("no frames arrived")
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(frame))
	if err != nil || config.Width > 960 || config.Height > 540 {
		t.Fatalf("frame %dx%d: %v", config.Width, config.Height, err)
	}

	halt()
	if got := width(ctx); got != 320 {
		t.Fatalf("viewport width after watching %d", got)
	}
	if fps := rate(); fps > 3 {
		t.Fatalf("page runs at %.1f FPS after watching", fps)
	}
}

// Run with BROCLI_TEST_CHROME set to the browser executable. Only a local
// page is used. A session an earlier watch left at watch size, with its flag
// script still installed, is put back by the next watch, and a flag script
// left behind has no effect at the low-power viewport.
func TestWatchRepairBrowser(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<body>page</body>`)
	}))
	defer server.Close()
	parent, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	opts := append(GraphicsOptions(LowPowerOptions(BaseOptions(false)), false, "swiftshader"), chromedp.ExecPath(path))
	var pool Pool
	ctx, closeWindow, err := pool.Open(parent, parent, "swiftshader", opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeWindow()
	if err := ConfigureLowPower(ctx); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(server.URL)); err != nil {
		t.Fatal(err)
	}
	flag := func() string {
		t.Helper()
		v, err := chromedp.Run(ctx, chromedp.Evaluate[string](`innerWidth + " " + ("__brocliWatched" in window ? String(window.__brocliWatched) : "unset")`))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	reload := func() {
		t.Helper()
		if err := chromedp.Do(ctx, chromedp.Navigate(server.URL)); err != nil {
			t.Fatal(err)
		}
	}

	// A flag script whose identifier was never learned.
	if _, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: watchFlagOn}); err != nil {
		t.Fatal(err)
	}
	reload()
	if got := flag(); got != "320 false" {
		t.Fatalf("stray flag script at low power: %s", got)
	}

	// What a failed undo leaves: watch size and a known flag script.
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(960, 540)); err != nil {
		t.Fatal(err)
	}
	if got := flag(); got != "960 true" {
		t.Fatalf("at watch size: %s", got)
	}
	script, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: "window.__brocliLeft = true;"})
	if err != nil {
		t.Fatal(err)
	}
	markUnrestored(ctx, []page.ScriptIdentifier{script.Identifier})

	watch, stopWatch := context.WithCancel(ctx)
	frames := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- StreamSession(ctx, watch, func([]byte) {
			select {
			case frames <- struct{}{}:
			default:
			}
		})
	}()
	select {
	case <-frames:
	case <-time.After(20 * time.Second):
		t.Fatal("no frames arrived")
	}
	stopWatch()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, stuck := unrestored.Load(ctx); stuck {
		t.Fatal("session still marked as not put back")
	}
	reload()
	if got := flag(); got != "320 false" {
		t.Fatalf("after watching: %s", got)
	}
	if left, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`window.__brocliLeft === true`)); err != nil || left {
		t.Fatalf("script from the failed undo still runs: %v %v", left, err)
	}
}
