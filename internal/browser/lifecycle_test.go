package browser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

func TestLifecycleStep(t *testing.T) {
	var l lifecycle
	for _, tc := range []struct {
		line, state, place string
		ok                 bool
	}{
		{"hello", "", "", false},
		{"[LIFECYCLE] somethingNew", "", "", false},
		{"[LIFECYCLE] ugcGameLuaWillStart", StateJoining, "", true},
		{"[LIFECYCLE] joinGameSucceeded", StateJoined, "", true},
		{"  [LIFECYCLE] defaultLoadingScreenRemoved placeId=3016661674", "Running", "3016661674", true},
		// After the first join, game scripts starting again mean a teleport.
		{"[LIFECYCLE] ugcGameLuaWillStart", StateTeleporting, "", true},
		{"[LIFECYCLE] defaultLoadingScreenRemoved placeId=5208655184", "Running", "5208655184", true},
		{"[LIFECYCLE] defaultLoadingScreenRemoved placeId=12x", "Running", "", true},
	} {
		change, ok := l.step(tc.line)
		if ok != tc.ok || change.state != tc.state || change.place != tc.place {
			t.Errorf("%q: got %+v %v, want %q %q %v", tc.line, change, ok, tc.state, tc.place, tc.ok)
		}
	}
}

// lifecycleRecorder records states and places in order.
type lifecycleRecorder struct {
	nopReporter
	mu     sync.Mutex
	events []string
}

func (r *lifecycleRecorder) Status(state string, _ context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, state)
}

func (r *lifecycleRecorder) SetPlace(id, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, "place "+id+" "+name)
}

func (r *lifecycleRecorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

func TestFollowLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &lifecycleRecorder{}
		s := Quiet(r)
		lines := make(chan string)
		names := map[string]string{"5208655184": "Second"}
		go s.followLifecycle(t.Context(), nil, lines, time.After(time.Minute), "3016661674", func(_ context.Context, id string) (string, error) {
			if name, ok := names[id]; ok {
				return name, nil
			}
			return "", errors.New("no name")
		})
		for _, l := range []string{
			"[LIFECYCLE] ugcGameLuaWillStart",
			"unrelated",
			"[LIFECYCLE] joinGameSucceeded",
			"[LIFECYCLE] defaultLoadingScreenRemoved placeId=3016661674", // the requested place: no change
			"[LIFECYCLE] ugcGameLuaWillStart",
			"[LIFECYCLE] defaultLoadingScreenRemoved placeId=5208655184",
		} {
			lines <- l
		}
		synctest.Wait()
		// The fallback must not fire once lifecycle lines were seen.
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		want := []string{StateJoining, StateJoined, "Running", StateTeleporting, "Running", "place 5208655184 ", "place 5208655184 Second"}
		if got := r.list(); !slices.Equal(got, want) {
			t.Fatalf("got  %q\nwant %q", got, want)
		}
	})
}

func TestFollowLifecycleFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &lifecycleRecorder{}
		go Quiet(r).followLifecycle(t.Context(), nil, make(chan string), time.After(noLifecycleAfter), "", nil)
		time.Sleep(noLifecycleAfter - time.Second)
		synctest.Wait()
		if got := r.list(); len(got) != 0 {
			t.Fatalf("early state %q", got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := r.list(); !slices.Equal(got, []string{"Running"}) {
			t.Fatalf("got %q, want Running after the fallback", got)
		}
	})
}

// A place lookup that finishes after the session moved on must not rename
// the newer place.
func TestFollowLifecycleStaleName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &lifecycleRecorder{}
		lines := make(chan string)
		go Quiet(r).followLifecycle(t.Context(), nil, lines, nil, "", func(ctx context.Context, id string) (string, error) {
			if id == "1" {
				time.Sleep(10 * time.Second) // slow
			}
			return "name" + id, nil
		})
		lines <- "[LIFECYCLE] defaultLoadingScreenRemoved placeId=1"
		lines <- "[LIFECYCLE] ugcGameLuaWillStart"
		lines <- "[LIFECYCLE] defaultLoadingScreenRemoved placeId=2"
		time.Sleep(time.Minute)
		synctest.Wait()
		want := []string{"Running", "place 1 ", StateTeleporting, "Running", "place 2 ", "place 2 name2"}
		if got := r.list(); !slices.Equal(got, want) {
			t.Fatalf("got  %q\nwant %q", got, want)
		}
	})
}

// Run with BROCLI_TEST_CHROME set to the browser executable. The page logs
// lifecycle lines from the page itself, with extra arguments, and from a
// worker.
func TestWatchLifecycleConsole(t *testing.T) {
	path := os.Getenv("BROCLI_TEST_CHROME")
	if path == "" {
		t.Skip("set BROCLI_TEST_CHROME to run browser integration test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/worker.js" {
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `console.log("[LIFECYCLE] ugcGameLuaWillStart"); postMessage(1);`)
			return
		}
		io.WriteString(w, `<script>
setTimeout(() => {
  console.log("[LIFECYCLE] ugcGameLuaWillStart");
  console.log("[LIFECYCLE]", "joinGameSucceeded");
  console.info("[LIFECYCLE] defaultLoadingScreenRemoved placeId=%s", "3016661674");
  const w = new Worker("/worker.js");
  w.onmessage = () => setTimeout(() => console.log("[LIFECYCLE] defaultLoadingScreenRemoved placeId=99"), 200);
}, 300);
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
	r := &lifecycleRecorder{}
	quiet := log.New(io.Discard, "", 0)
	watch, stop := context.WithCancel(ctx)
	defer stop()
	var mu sync.Mutex
	var file strings.Builder
	lines := make(chan string, 64)
	go watchConsole(watch, func(l consoleLine) {
		mu.Lock()
		writeConsole(&file, l)
		mu.Unlock()
		if isLifecycle(l.text) {
			lines <- l.text
		}
	})
	go Session{Out: quiet, Err: quiet, Report: r}.watchLifecycle(watch, ctx, lines, "", "3016661674")
	if err := chromedp.Do(ctx, chromedp.Navigate(server.URL)); err != nil {
		t.Fatal(err)
	}
	// Page lines, a format string and split arguments, then the worker's
	// ugcGameLuaWillStart (a teleport, since the page already joined).
	want := []string{StateJoining, StateJoined, "Running", StateTeleporting, "Running", "place 99 "}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(r.list()) < len(want) {
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	t.Logf("console log:\n%s", file.String())
	mu.Unlock()
	if got := r.list(); !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestConsoleText(t *testing.T) {
	str := func(s string) *runtime.RemoteObject {
		return &runtime.RemoteObject{Type: runtime.RemoteObjectTypeString, Value: []byte(strconv.Quote(s))}
	}
	num := &runtime.RemoteObject{Type: runtime.RemoteObjectTypeNumber, Value: []byte("42"), Description: "42"}
	for _, tc := range []struct {
		args []*runtime.RemoteObject
		want string
	}{
		{nil, ""},
		{[]*runtime.RemoteObject{str("[LIFECYCLE] joinGameSucceeded")}, "[LIFECYCLE] joinGameSucceeded"},
		{[]*runtime.RemoteObject{str("[LIFECYCLE]"), str("joinGameSucceeded")}, "[LIFECYCLE] joinGameSucceeded"},
		{[]*runtime.RemoteObject{str("a placeId=%s"), str("7"), num}, "a placeId=7 42"},
		{[]*runtime.RemoteObject{str("%cstyled %d%%"), str("color:red"), num}, "styled 42%"},
		{[]*runtime.RemoteObject{num, str("x")}, "42 x"},
	} {
		if got := consoleText(tc.args); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
