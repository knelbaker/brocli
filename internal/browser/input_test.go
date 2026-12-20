package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"roblox-cli/internal/actions"
)

// Run with BROCLI_TEST_CHROME set to the browser executable. A local page
// records the trusted key and mouse events an action produces.
func TestPerform(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<body style="margin:0"><canvas width="320" height="180"></canvas><script>
window.log=[];
const rec=e=>{if(e.isTrusted)log.push(e.type+":"+(e.code||e.button))};
addEventListener("keydown",e=>{if(!e.repeat)rec(e)});addEventListener("keyup",rec);
addEventListener("mousedown",e=>{if(e.isTrusted)log.push("mousedown:"+e.button+"@"+e.clientX+","+e.clientY)});
addEventListener("mouseup",rec);addEventListener("contextmenu",e=>e.preventDefault());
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
		v, err := chromedp.Run(ctx, chromedp.Evaluate[string](`log.splice(0).join(" ")`))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	parse := func(src string) actions.Action {
		t.Helper()
		a, err := actions.Parse("test", strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	if err := Perform(ctx, parse("press space")); !errors.Is(err, ErrNotWebPlay) {
		t.Fatalf("ran outside Web Play: %v", err)
	}
	a := parse("press space\nhold w 50ms\nclick 0.25 0.5\nclick right\nclick 150px 150px\ntype hi")
	if err := perform(ctx, a, server.URL); err != nil {
		t.Fatal(err)
	}
	want := "keydown:Space keyup:Space keydown:KeyW keyup:KeyW mousedown:0@80,90 mouseup:0 mousedown:2@160,90 mouseup:2 mousedown:0@150,150 mouseup:0 keydown:KeyH keyup:KeyH keydown:KeyI keyup:KeyI"
	if got := read(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}

	if err := perform(ctx, parse("click 400px 10px"), server.URL); err == nil || !strings.Contains(err.Error(), "outside the 320x180 window") {
		t.Fatalf("expected an out-of-window error, got %v", err)
	}

	// Cancelling during a hold still releases the key.
	hold, stop := context.WithCancel(ctx)
	go func() { time.Sleep(200 * time.Millisecond); stop() }()
	if err := perform(hold, parse("down shift\nhold a 5s"), server.URL); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if got := read(); got != "keydown:ShiftLeft keydown:KeyA keyup:KeyA keyup:ShiftLeft" && got != "keydown:ShiftLeft keydown:KeyA keyup:ShiftLeft keyup:KeyA" {
		t.Fatalf("held keys not released: %s", got)
	}
}
