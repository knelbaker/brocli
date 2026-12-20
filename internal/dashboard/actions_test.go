package dashboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"roblox-cli/internal/accounts"
	"roblox-cli/internal/actions"
	"roblox-cli/internal/browser"
)

func TestActionMenu(t *testing.T) {
	dir := t.TempDir()
	saveFixture(t, dir, "jump.action", "press space")
	saveFixture(t, dir, "walk.action", "hold w 2s")
	saveFixture(t, dir, "broken.action", "fly")
	d := New([]accounts.Account{{Line: 1}})
	d.ActionsDir = dir
	m := d.openActions()
	frame := m.view(d.snapshot()[0], 0, 80, 16)
	for _, want := range []string{"Run action", "jump", "walk", "1 file(s) skipped", "* run on all running"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("missing %q in %s", want, frame)
		}
	}
	if choice, _, done := m.key('j', true); choice != nil || done || m.selected != 1 {
		t.Fatal("j should move down")
	}
	if choice, all, done := m.key('*', true); choice == nil || choice.Name != "walk" || !all || !done {
		t.Fatal("* should choose for all accounts")
	}
	if choice, _, done := m.key(27, false); choice != nil || done {
		t.Fatal("escape sequence prefix should not close the menu")
	}
	if _, _, done := m.key(27, true); !done {
		t.Fatal("lone Esc should close the menu")
	}
	empty := (&Dashboard{ActionsDir: filepath.Join(dir, "none")}).openActions()
	if !strings.Contains(empty.view(accountState{}, 0, 80, 16), "No .action files") {
		t.Fatal("empty directory not explained")
	}
}

func TestRunActionRefusesIdleAccounts(t *testing.T) {
	d := New([]accounts.Account{{Line: 1}, {Line: 2}})
	a := actions.Action{Name: "jump", Steps: []actions.Step{{Kind: actions.Press, Key: "space"}}}
	if d.runAction(0, a) || d.runActionAll(a) != 0 {
		t.Fatal("ran an action on a queued account without a page")
	}
	d.rows[0].Status("Running", nil)
	if d.runAction(0, a) || d.cancelAction(0) {
		t.Fatal("ran an action without a browser page")
	}
}

func TestActionStatus(t *testing.T) {
	d := New([]accounts.Account{{Line: 1}})
	d.rows[0].Status("Running", nil)
	d.rows[0].data.action = "farm-loop"
	frame := regexp.MustCompile("\033\\[[0-9;]*[A-Za-z]").ReplaceAllString(renderDashboard(d.snapshot(), measurements{}, 0, 80, 24, ""), "")
	for _, want := range []string{"▶ farm-loop", "Running action farm-loop", "c cancel", "e action"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("missing %q in %s", want, frame)
		}
	}
	for err, want := range map[error]string{
		nil:                     "line 4: farm done",
		context.Canceled:        "line 4: farm cancelled",
		browser.ErrNotWebPlay:   "line 4: farm skipped, not in Web Play",
		errors.New("step 2: x"): "line 4: farm failed (step 2: x)",
	} {
		if got := (actionResult{4, "farm", err}).notice(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// Run with BROCLI_TEST_CHROME set to the browser executable. The local page
// isn't Web Play, so Perform refuses it; this checks the dashboard plumbing:
// busy marking, refusal of a second action, and the result notice.
func TestRunActionOnPage(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<canvas></canvas>") }))
	defer server.Close()
	parent, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	opts := append(browser.GraphicsOptions(browser.BaseOptions(false), false, "swiftshader"), chromedp.ExecPath(path))
	var pool browser.Pool
	page, closeWindow, err := pool.Open(parent, parent, "swiftshader", opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeWindow()
	if err := chromedp.Do(page, chromedp.Navigate(server.URL)); err != nil {
		t.Fatal(err)
	}
	d := New([]accounts.Account{{Line: 7}})
	d.rows[0].Status("Running", page)
	a := actions.Action{Name: "jump", Steps: []actions.Step{{Kind: actions.Press, Key: "space"}}}
	if !d.runAction(0, a) {
		t.Fatal("action refused on a running account")
	}
	select {
	case r := <-d.actionResults:
		if got := r.notice(); got != "line 7: jump skipped, not in Web Play" {
			t.Fatal(got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no action result")
	}
	if d.snapshot()[0].action != "" {
		t.Fatal("account still marked busy")
	}
}
