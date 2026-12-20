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
