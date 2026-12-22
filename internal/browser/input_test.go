package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"roblox-cli/internal/actions"
)

// Run with BROCLI_TEST_CHROME set to the browser executable. A local page
// records the events a script dispatches and paints its canvas red on the
// left and white on the right.
func TestPerform(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<body style="margin:0;overflow:hidden"><canvas width="640" height="360" style="width:100vw;height:100vh;display:block"></canvas><script>
const c = document.querySelector("canvas"), g = c.getContext("2d");
g.fillStyle = "#fff"; g.fillRect(0, 0, 640, 360); g.fillStyle = "#f00"; g.fillRect(0, 0, 320, 360);
window.events = [];
for (const t of ["keydown", "keyup"]) addEventListener(t, e => events.push(t + ":" + e.code + (e.shiftKey ? "+shift" : "") + ":" + e.keyCode));
for (const t of ["mousedown", "mouseup", "click", "contextmenu"]) addEventListener(t, e => { if (t === "contextmenu") e.preventDefault(); events.push(t + ":" + e.button + "@" + e.clientX + "," + e.clientY) });
</script>`)
	}))
	defer server.Close()
	parent, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	opts := append(GraphicsOptions(LowPowerOptions(BaseOptions(false)), false, "swiftshader"), chromedp.ExecPath(path))
	var pool Pool
	ctx, closeWindow, err := pool.Open(parent, parent, "swiftshader", opts, false)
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
	read := func() string {
		t.Helper()
		v, err := chromedp.Run(ctx, chromedp.Evaluate[string](`events.splice(0).join(" ")`))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	var mu sync.Mutex
	var logs []string
	logf := func(s string) { mu.Lock(); logs = append(logs, s); mu.Unlock() }
	run := func(src string) error {
		return perform(ctx, actions.Script{Name: "test", Source: src}, logf, server.URL)
	}

	if err := Perform(ctx, actions.Script{Name: "test", Source: `press("space")`}, logf); !errors.Is(err, ErrNotWebPlay) {
		t.Fatalf("ran outside Web Play: %v", err)
	}
	if err := run(`
press("space");
await hold("w", 50);
const {width, height} = size();
click(width / 4, height / 2);
click();
click(150, 150, "right");
down("shift"); press("a"); up("shift");
type("hi");
const shot = await screenshot(), red = shot.pixel(10, 10), white = await pixel(300, 10);
log(width, height, red.r, red.g, white.g, { ok: true });
log(canvas instanceof HTMLCanvasElement, canvas.width, canvas === document.querySelector("canvas"));
`); err != nil {
		t.Fatal(err)
	}
	want := "keydown:Space:32 keyup:Space:32 keydown:KeyW:87 keyup:KeyW:87 " +
		"mousedown:0@80,90 mouseup:0@80,90 click:0@80,90 mousedown:0@160,90 mouseup:0@160,90 click:0@160,90 " +
		"mousedown:2@150,150 mouseup:2@150,150 contextmenu:2@150,150 " +
		"keydown:ShiftLeft+shift:16 keydown:KeyA+shift:65 keyup:KeyA+shift:65 keyup:ShiftLeft:16 " +
		"keydown:KeyH:72 keyup:KeyH:72 keydown:KeyI:73 keyup:KeyI:73"
	if got := read(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	mu.Lock()
	if got := strings.Join(logs, "|"); got != `320 180 255 0 255 {"ok":true}|true 640 true` {
		t.Fatalf("logs %q", got)
	}
	mu.Unlock()

	// The page's own JavaScript can't see the helpers or the script.
	if v, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`typeof press + typeof __brocli + typeof width + typeof canvas`)); v != "undefinedundefinedundefinedundefined" {
		t.Fatalf("script leaked into the page: %s", v)
	}

	// log() keeps a line of 20,000 characters whole and cuts a longer one.
	for n, want := range map[int]int{20000: 20000, 20001: 20000, 500: 500} {
		mu.Lock()
		logs = nil
		mu.Unlock()
		if err := run(fmt.Sprintf(`log("x".repeat(%d))`, n)); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		if len(logs) != 1 || len(logs[0]) != want {
			t.Errorf("log of %d characters: got %d lines, want one of %d", n, len(logs), want)
		}
		mu.Unlock()
	}

	for src, want := range map[string]string{
		"\n\nthrow new Error('boom')": "Error: boom at test.js:3",
		"press('nope')":               "unknown key",
		"click(9999, 0)":              "outside the 320x180 window",
		"for (":                       "SyntaxError",
	} {
		if err := run(src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}

	// Cancelling during a hold rejects the wait and releases every held key.
	hold, stop := context.WithCancel(ctx)
	time.AfterFunc(200*time.Millisecond, stop)
	if err := perform(hold, actions.Script{Name: "hold", Source: `down("shift"); await hold("a", 5000); log("not reached")`}, logf, server.URL); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	got := read()
	if !strings.HasPrefix(got, "keydown:ShiftLeft+shift:16 keydown:KeyA+shift:65 ") || !strings.Contains(got, "keyup:KeyA") || !strings.Contains(got, "keyup:ShiftLeft") {
		t.Fatalf("held keys not released: %s", got)
	}
}

// Roblox renders with WebGPU, whose canvas is blank outside an animation
// frame. screenshot() must still read the drawn colour.
func TestScreenshotWebGPU(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<body style="margin:0"><canvas width="320" height="180"></canvas><script>
(async () => {
  const adapter = await navigator.gpu?.requestAdapter();
  if (!adapter) { window.state = "no adapter"; return; }
  const device = await adapter.requestDevice(), c = document.querySelector("canvas"), ctx = c.getContext("webgpu");
  ctx.configure({ device, format: navigator.gpu.getPreferredCanvasFormat() });
  (function frame() {
    const e = device.createCommandEncoder();
    e.beginRenderPass({ colorAttachments: [{ view: ctx.getCurrentTexture().createView(), clearValue: { r: 0, g: 1, b: 0, a: 1 }, loadOp: "clear", storeOp: "store" }] }).end();
    device.queue.submit([e.finish()]);
    requestAnimationFrame(frame);
  })();
  window.state = "drawing";
})();
</script>`)
	}))
	defer server.Close()
	parent, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	backend := defaultHeadlessBackend
	if runtime.GOOS == "darwin" {
		backend = "0"
	}
	opts := append(GraphicsOptions(BaseOptions(false), false, backend), chromedp.ExecPath(path))
	var pool Pool
	ctx, closeWindow, err := pool.Open(parent, parent, backend, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeWindow()
	if err := chromedp.Do(ctx, chromedp.Navigate(server.URL)); err != nil {
		t.Fatal(err)
	}
	state, err := chromedp.Run(ctx, chromedp.Evaluate[string](`new Promise(r => { const poll = () => window.state ? r(window.state) : setTimeout(poll, 50); poll(); })`, chromedp.EvalAwaitPromise))
	if err != nil || state != "drawing" {
		t.Skipf("WebGPU unavailable here: %q %v", state, err)
	}
	lines := make(chan string, 1)
	src := `const p = await pixel(10, 10); log(p.r, p.g, p.b, p.a)`
	if err := perform(ctx, actions.Script{Name: "gpu", Source: src}, func(s string) { lines <- s }, server.URL); err != nil {
		t.Fatal(err)
	}
	if got := <-lines; got != "0 255 0 255" {
		t.Fatalf("WebGPU pixel %q, want green", got)
	}
}

// The action log gets the start line, every log line and how the action
// ended, each stamped with the UTC time of day.
func TestLogAction(t *testing.T) {
	stamp := `\d\d:\d\d:\d\d\.\d\d\d `
	for _, tc := range []struct {
		name string
		err  error
		end  string
	}{
		{"clean", nil, "== action end: <nil>"},
		{"error", errors.New("Error: boom at farm.js:3"), "== action end: Error: boom at farm.js:3"},
		{"cancel", context.Canceled, "== action end: context canceled"},
	} {
		var b strings.Builder
		var got []string
		before := time.Now().UTC()
		logf, end := LogAction(&b, "farm", func(s string) { got = append(got, s) })
		logf("round 1")
		logf("two\nlines")
		end(tc.err)
		want := `^` + stamp + `== action farm start\n` + stamp + `round 1\n` + stamp + "two\nlines\n" + stamp + regexp.QuoteMeta(tc.end) + `\n$`
		if !regexp.MustCompile(want).MatchString(b.String()) {
			t.Errorf("%s: got %q", tc.name, b.String())
		}
		if strings.Join(got, "|") != "round 1|two\nlines" {
			t.Errorf("%s: lines not passed on: %q", tc.name, got)
		}
		if h := b.String()[:2]; h != before.Format("15") && h != time.Now().UTC().Format("15") {
			t.Errorf("%s: time %s is not UTC", tc.name, b.String()[:12])
		}
	}
}

// Actions on accounts that share a log file never split each other's lines.
func TestLogActionConcurrent(t *testing.T) {
	var b strings.Builder
	var w sync.WaitGroup
	line := strings.Repeat("x", 20000)
	for range 8 {
		w.Go(func() {
			logf, end := LogAction(&b, "farm", func(string) {})
			for range 20 {
				logf(line)
			}
			end(nil)
		})
	}
	w.Wait()
	for _, l := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
		if text := l[13:]; text != line && text != "== action farm start" && text != "== action end: <nil>" {
			t.Fatalf("broken line %.40q", l)
		}
	}
}
