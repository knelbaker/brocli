package dashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"roblox-cli/internal/browser"
)

// Run with BROCLI_TEST_CHROME set to the browser executable. Two windows in one
// shared browser should produce a single per-process CPU sample plus page
// metrics for each window.
func TestMeasureSharedBrowser(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<canvas width="320" height="180"></canvas>`)
	}))
	defer server.Close()
	parent, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	opts := append(browser.GraphicsOptions(browser.LowPowerOptions(browser.BaseOptions(false)), false, "swiftshader"), chromedp.ExecPath(path))
	var pool browser.Pool
	var rows []accountState
	for range 2 {
		ctx, closeWindow, err := pool.Open(parent, parent, "swiftshader", opts, true)
		if err != nil {
			t.Fatal(err)
		}
		defer closeWindow()
		if err := chromedp.Do(ctx, chromedp.Navigate(server.URL)); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, accountState{ctx: ctx, pid: chromedp.FromContext(ctx).Browser.Process().Pid, state: "Running"})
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
}
