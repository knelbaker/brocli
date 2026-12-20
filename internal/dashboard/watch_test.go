package dashboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWatchPort(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:6082")
	if err != nil {
		t.Skip("port 6082 is in use on this machine")
	}
	probe.Close()
	taken, err := net.Listen("tcp", "127.0.0.1:6081")
	if err == nil {
		defer taken.Close()
	}
	ln, err := listenWatch()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().(*net.TCPAddr)
	if addr.Port != 6082 || !addr.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		t.Fatalf("listening on %v", addr)
	}
}

// fakeSessions records what the watcher asks of each session.
type fakeSessions struct {
	mu       sync.Mutex
	lifted   map[context.Context]int
	restored map[context.Context]int
	frames   chan []byte
	undo     error // what each capture returns
}

func newFakeSessions() *fakeSessions {
	return &fakeSessions{lifted: map[context.Context]int{}, restored: map[context.Context]int{}, frames: make(chan []byte)}
}

func (f *fakeSessions) capture(session, watch context.Context, publish func([]byte)) error {
	f.mu.Lock()
	f.lifted[session]++
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.restored[session]++
		f.mu.Unlock()
	}()
	for {
		select {
		case frame := <-f.frames:
			publish(frame)
		case <-watch.Done():
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.undo
		}
	}
}

func (f *fakeSessions) counts(session context.Context) (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lifted[session], f.restored[session]
}

func TestWatchServerFrames(t *testing.T) {
	fake := newFakeSessions()
	w := &watcher{capture: fake.capture}
	defer w.close()
	session, cancel := context.WithCancel(t.Context())
	defer cancel()

	if err := w.toggle(nil, "idle", false); err == nil {
		t.Fatal("watching a row that is not live should fail")
	}
	if err := w.toggle(session, "alpha <1>", true); err != nil {
		t.Fatal(err)
	}
	url := w.url()
	if !strings.HasPrefix(url, "http://localhost:") || !strings.Contains(w.notice(), url) {
		t.Fatalf("url %q, notice %q", url, w.notice())
	}
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "alpha &lt;1&gt;") || !strings.Contains(string(body), `src="/stream"`) {
		t.Fatalf("page: %s", body)
	}

	resp, err = http.Get(url + "stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	media, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "multipart/x-mixed-replace" {
		t.Fatalf("content type %q: %v", resp.Header.Get("Content-Type"), err)
	}
	parts := multipart.NewReader(resp.Body, params["boundary"])
	for i := range 3 {
		want := []byte(fmt.Sprintf("\xff\xd8frame %d", i))
		fake.frames <- want
		part, err := parts.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		// A part ends only at the next boundary, so read its declared length.
		got := make([]byte, len(want))
		_, err = io.ReadFull(part, got)
		if err != nil || part.Header.Get("Content-Type") != "image/jpeg" || part.Header.Get("Content-Length") != fmt.Sprint(len(want)) || !bytes.Equal(got, want) {
			t.Fatalf("part %d: %q %q %v", i, part.Header.Get("Content-Type"), got, err)
		}
	}

	if err := w.toggle(session, "alpha <1>", true); err != nil {
		t.Fatal(err)
	}
	if w.notice() != "" {
		t.Fatalf("notice after stop: %q", w.notice())
	}
	resp, err = http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "Nothing is being watched") || strings.Contains(string(body), "alpha") {
		t.Fatalf("idle page: %s", body)
	}
}

func TestWatchSwitch(t *testing.T) {
	fake := newFakeSessions()
	w := &watcher{capture: fake.capture}
	defer w.close()
	first, cancelFirst := context.WithCancel(t.Context())
	defer cancelFirst()
	second, cancelSecond := context.WithCancel(t.Context())
	defer cancelSecond()
	if err := w.toggle(first, "first", true); err != nil {
		t.Fatal(err)
	}
	if err := w.toggle(second, "second", true); err != nil {
		t.Fatal(err)
	}
	if lifted, restored := fake.counts(first); lifted != 1 || restored != 1 {
		t.Fatalf("first: lifted %d, restored %d", lifted, restored)
	}
	// The capture starts in the background.
	deadline := time.Now().Add(5 * time.Second)
	for lifted, _ := fake.counts(second); lifted == 0 && time.Now().Before(deadline); lifted, _ = fake.counts(second) {
		time.Sleep(10 * time.Millisecond)
	}
	if lifted, restored := fake.counts(second); lifted != 1 || restored != 0 {
		t.Fatalf("second: lifted %d, restored %d", lifted, restored)
	}
	if !strings.Contains(w.notice(), "second") {
		t.Fatalf("notice %q", w.notice())
	}
	if err := w.toggle(second, "second", true); err != nil {
		t.Fatal(err)
	}
	if lifted, restored := fake.counts(second); lifted != 1 || restored != 1 || w.notice() != "" {
		t.Fatalf("second: lifted %d, restored %d, notice %q", lifted, restored, w.notice())
	}
}

// A failed undo leaves a notice naming the session until the next watch key.
func TestWatchUndoFailed(t *testing.T) {
	fake := newFakeSessions()
	fake.undo = errors.New("timed out")
	w := &watcher{capture: fake.capture}
	defer w.close()
	first, cancelFirst := context.WithCancel(t.Context())
	defer cancelFirst()
	second, cancelSecond := context.WithCancel(t.Context())
	defer cancelSecond()
	if err := w.toggle(first, "first", true); err != nil {
		t.Fatal(err)
	}
	if err := w.toggle(second, "second", true); err != nil {
		t.Fatal(err)
	}
	if notice := w.notice(); !strings.Contains(notice, "Watching second") || !strings.Contains(notice, "first may still be at watch size") {
		t.Fatalf("notice after switching: %q", notice)
	}
	fake.mu.Lock()
	fake.undo = nil
	fake.mu.Unlock()
	if err := w.toggle(second, "second", true); err != nil {
		t.Fatal(err)
	}
	if notice := w.notice(); notice != "" {
		t.Fatalf("notice after a clean stop: %q", notice)
	}
	fake.mu.Lock()
	fake.undo = errors.New("timed out")
	fake.mu.Unlock()
	if err := w.toggle(first, "first", true); err != nil {
		t.Fatal(err)
	}
	if err := w.toggle(first, "first", true); err != nil {
		t.Fatal(err)
	}
	if notice := w.notice(); !strings.HasPrefix(notice, "Could not return first to low-power mode") {
		t.Fatalf("notice after stopping: %q", notice)
	}
}

func TestWatchStopsWithSession(t *testing.T) {
	fake := newFakeSessions()
	w := &watcher{capture: fake.capture}
	session, cancel := context.WithCancel(t.Context())
	if err := w.toggle(session, "gone", true); err != nil {
		t.Fatal(err)
	}
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for w.notice() != "" {
		if time.Now().After(deadline) {
			t.Fatal("watching did not stop with the session")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, restored := fake.counts(session); restored != 1 {
		t.Fatalf("restored %d", restored)
	}
	url := w.url()
	w.close()
	if _, err := http.Get(url); err == nil {
		t.Fatal("server still answers after close")
	}
}

func TestWatchRejectsForeignHost(t *testing.T) {
	w := &watcher{capture: newFakeSessions().capture}
	defer w.close()
	if err := w.serve(); err != nil {
		t.Fatal(err)
	}
	base := w.url()
	status := func(path, host, origin string) int {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "GET", base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, path := range []string{"", "stream"} {
		for _, c := range []struct {
			host, origin string
			want         int
		}{
			{"evil.example:6081", "", http.StatusForbidden},
			{"evil.example", "", http.StatusForbidden},
			{"localhost.evil.example:6081", "", http.StatusForbidden},
			{"localhost:6081", "", http.StatusOK},
			{"127.0.0.1:6081", "", http.StatusOK},
			{"[::1]:6081", "", http.StatusOK},
			{"localhost", "", http.StatusOK},
			{"localhost:6081", "http://evil.example", http.StatusForbidden},
			{"localhost:6081", "http://evil.example:6081", http.StatusForbidden},
			{"localhost:6081", "null", http.StatusForbidden},
			{"localhost:6081", "http://localhost:6081", http.StatusOK},
			{"127.0.0.1:6081", "http://127.0.0.1:6081", http.StatusOK},
		} {
			if got := status(path, c.host, c.origin); got != c.want {
				t.Errorf("/%s Host %q Origin %q: got %d, want %d", path, c.host, c.origin, got, c.want)
			}
		}
	}
}

// Any listen error moves on to the next port, for at most 20 ports.
func TestWatchPortAnyError(t *testing.T) {
	var tried []string
	failFirst := func(n int) func(string, string) (net.Listener, error) {
		return func(network, address string) (net.Listener, error) {
			tried = append(tried, address)
			if len(tried) <= n {
				return nil, fmt.Errorf("listen %s: permission denied", address)
			}
			return net.Listen(network, "127.0.0.1:0")
		}
	}
	ln, err := listenNext(failFirst(3))
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	if fmt.Sprint(tried) != "[127.0.0.1:6081 127.0.0.1:6082 127.0.0.1:6083 127.0.0.1:6084]" {
		t.Fatal(tried)
	}
	tried = nil
	if _, err := listenNext(failFirst(100)); err == nil || err.Error() != "listen 127.0.0.1:6100: permission denied" || len(tried) != 20 {
		t.Fatal(err, tried)
	}
}

// The watch hint shows only when it fits together with the quit hint, so it
// never pushes the quit hint off the footer.
func TestFooterWatchHint(t *testing.T) {
	strip := regexp.MustCompile("\033\\[[0-9;]*[mHJK]")
	footer := func(rows []accountState, selected, width int) string {
		lines := strings.Split(strip.ReplaceAllString(renderDashboard(rows, measurements{}, selected, width, 16, ""), ""), "\r\n")
		return lines[len(lines)-2]
	}
	rows := []accountState{{state: "Running"}}
	for _, width := range []int{69, 75, 85, 140} {
		if line := footer(rows, 0, width); !strings.Contains(line, "w watch") || !strings.Contains(line, "q quit") {
			t.Fatalf("%d: %q", width, line)
		}
	}
	// The action and first/last hints leave no room for it at these widths.
	for _, width := range []int{65, 68, 76, 80, 84} {
		if line := footer(rows, 0, width); strings.Contains(line, "watch") || !strings.Contains(line, "q quit") {
			t.Fatalf("%d: %q", width, line)
		}
	}
	if line := footer(rows, 0, 56); strings.Contains(line, "watch") {
		t.Fatalf("56: %q", line)
	}
	many := make([]accountState, 1000)
	for i := range many {
		many[i].state = "Running"
	}
	for width := 56; width <= 140; width++ {
		for _, line := range []string{footer(rows, 0, width), footer(many, 999, width)} {
			if strings.Contains(line, "watch") && !strings.Contains(line, "q quit") {
				t.Fatalf("quit hint cut off at %d: %q", width, line)
			}
		}
	}
	if line := footer(many, 999, 84); !strings.Contains(line, "q quit") {
		t.Fatalf("quit hint cut off: %q", line)
	}
}
