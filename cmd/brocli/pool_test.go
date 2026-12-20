package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Run with BROCLI_TEST_CHROME set to the browser executable. No account data
// or external site is used.
func TestSharedWindows(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<body style="margin:0"><canvas width="320" height="180"></canvas>
<script>window.clicks=0;document.querySelector("canvas").onclick=e=>{
if(e.isTrusted && e.clientX===160 && e.clientY===90) clicks++
}</script>`)
	}))
	defer server.Close()
	parent, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	opts := append(graphicsOptions(lowPowerOptions(baseOptions(false)), false, "swiftshader"), chromedp.ExecPath(path))
	var pool browserPool
	var windows []context.Context
	var closes []func()
	target := strings.Replace(gameClickTarget, "https://play.roblox.com", server.URL, 1)
	firstCtx, stopFirst := context.WithCancel(parent)
	defer stopFirst()
	for i := 0; i < 20; i++ {
		accountCtx := parent
		if i == 0 {
			accountCtx = firstCtx
		}
		ctx, closeWindow, err := pool.open(parent, accountCtx, "swiftshader", opts, true)
		if err != nil {
			t.Fatal(err)
		}
		closeOnce := sync.OnceFunc(closeWindow)
		defer closeOnce()
		closes = append(closes, closeOnce)
		windows = append(windows, ctx)
		if err := configureLowPower(ctx); err != nil {
			t.Fatal(err)
		}
		if err := chromedp.Do(ctx, chromedp.Navigate(server.URL)); err != nil {
			t.Fatal(err)
		}
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[string](fmt.Sprintf("document.cookie='id=%d'", i))); err != nil {
			t.Fatal(err)
		}
	}
	if n := pool.stats.browsers.Load(); n != 4 {
		t.Fatalf("got %d browsers", n)
	}
	check := func(i, want int) {
		t.Helper()
		v, err := chromedp.Run(windows[i], chromedp.Evaluate[string]("[document.cookie,document.visibilityState,clicks].join('/')"))
		if err != nil || v != fmt.Sprintf("id=%d/visible/%d", i, want) {
			t.Fatalf("window %d: %q, %v", i, v, err)
		}
	}
	for i, ctx := range windows {
		check(i, 0)
		if err := clickCanvas(ctx, target); err != nil {
			t.Fatal(err)
		}
		check(i, 1)
	}
	stopFirst()
	select {
	case <-windows[0].Done():
	case <-time.After(2 * time.Second):
		t.Fatal("window did not stop")
	}
	closes[0]()
	for i := 1; i < len(windows); i++ {
		check(i, 1)
		if err := clickCanvas(windows[i], target); err != nil {
			t.Fatal(err)
		}
		check(i, 2)
	}

	sample, rss, err := sampleProcesses(windows[1])
	if err != nil || len(sample.cpu) < 2 || rss == 0 {
		t.Fatalf("process sample %v %d %v", sample, rss, err)
	}
	rows := []accountState{}
	for _, window := range windows[1:3] {
		rows = append(rows, accountState{ctx: window, pid: chromedp.FromContext(window).Browser.Process().Pid, state: "Running"})
	}
	first := measure(parent, rows, measurements{})
	second := measure(parent, rows, first)
	if len(second.browsers) != 1 || !second.browsers[rows[0].pid].valid {
		t.Fatal("expected a single shared CPU sample")
	}
	for _, r := range rows {
		if page := second.pages[r.ctx]; page.busy == "" || page.heap == "" {
			t.Fatalf("missing page metrics: %+v", page)
		}
	}
	// Accelerate the first minute on this local page and trigger its load phase.
	script := strings.Replace(limitFrames, "https://play.roblox.com", server.URL, 1)
	script = strings.Replace(script, "60000", "3000", 1)
	script += `
	let canvas=document.querySelector("canvas").getContext("2d");
	function paint(t){canvas.fillStyle="rgb("+Math.floor(t/10)%255+",0,0)";canvas.fillRect(0,0,320,180);requestAnimationFrame(paint)}
	requestAnimationFrame(paint);`
	if _, err := chromedp.Run(windows[1], chromedp.Evaluate[int](script)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []float64{15, 5, 2} {
		if want == 5 {
			if _, err := chromedp.Run(windows[1], chromedp.Evaluate[bool](`window.dispatchEvent(new Event("load"))`)); err != nil {
				t.Fatal(err)
			}
		}
		if want == 2 {
			time.Sleep(1500 * time.Millisecond)
		}
		rate, err := sampleFrames(windows[1], 2*time.Second)
		t.Logf("compositor %.1f FPS, target %.0f", rate, want)
		if err != nil || rate < want-max(1, want*0.25) || rate > want+1 {
			t.Fatalf("frame sample %.1f: %v", rate, err)
		}
	}
	for _, closeWindow := range closes {
		closeWindow()
	}
	if pool.stats.browsers.Load() != 0 || len(pool.groups) != 0 {
		t.Fatal("browser groups remained after closing all accounts")
	}
}
