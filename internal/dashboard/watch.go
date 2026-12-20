package dashboard

import (
	"context"
	"errors"
	"fmt"
	"html"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const watchPort = 6081

// watcher streams one session at a time to a local page. capture runs until
// watch ends, then undoes whatever it changed in the session, and returns an
// error when that undo failed.
type watcher struct {
	capture func(session, watch context.Context, publish func([]byte)) error

	mu      sync.Mutex
	server  *http.Server
	port    int
	session context.Context // nil when nothing is watched
	label   string
	stop    context.CancelFunc
	done    chan struct{}
	gen     int // changes whenever watching starts or stops
	frame   []byte
	seq     int
	changed chan struct{} // closed on every frame and every start or stop
	stuck   string        // a session whose undo failed, until the next watch key
}

// listenWatch binds 127.0.0.1 on watchPort or the next free port above it.
func listenWatch() (net.Listener, error) {
	return listenNext(net.Listen)
}

// listenNext tries watchPort and the 19 ports above it, moving on after any
// error, and returns the last error when none is free.
func listenNext(listen func(network, address string) (net.Listener, error)) (net.Listener, error) {
	var err error
	for port := watchPort; port < watchPort+20; port++ {
		var ln net.Listener
		if ln, err = listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			return ln, nil
		}
	}
	return nil, err
}

// toggle handles the watch key for a row: it stops watching the watched
// session, and otherwise switches to the given session when it is live.
func (w *watcher) toggle(session context.Context, label string, live bool) error {
	w.mu.Lock()
	watched := w.session != nil && w.session == session
	w.stuck = ""
	w.mu.Unlock()
	if watched {
		w.halt()
		return nil
	}
	if session == nil || !live {
		return errors.New("Only a running session can be watched")
	}
	if err := w.serve(); err != nil {
		return fmt.Errorf("cannot start the watch page: %w", err)
	}
	w.halt()
	watch, stop := context.WithCancel(session)
	done := make(chan struct{})
	w.mu.Lock()
	w.session, w.label, w.stop, w.done = session, label, stop, done
	w.frame, w.gen = nil, w.gen+1
	w.notify()
	w.mu.Unlock()
	go func() {
		defer close(done)
		err := w.capture(session, watch, func(frame []byte) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.done == done {
				w.frame, w.seq = frame, w.seq+1
				w.notify()
			}
		})
		stop()
		w.mu.Lock()
		if err != nil {
			w.stuck = label
		}
		if w.done == done {
			w.clear()
		}
		w.mu.Unlock()
	}()
	return nil
}

// halt stops watching and waits until the session is restored.
func (w *watcher) halt() {
	w.mu.Lock()
	stop, done := w.stop, w.done
	if done != nil {
		w.clear()
	}
	w.mu.Unlock()
	if done != nil {
		stop()
		<-done
	}
}

// clear forgets the watched session. The caller holds mu.
func (w *watcher) clear() {
	w.session, w.label, w.stop, w.done = nil, "", nil, nil
	w.frame, w.gen = nil, w.gen+1
	w.notify()
}

// notify wakes the streams. The caller holds mu.
func (w *watcher) notify() {
	if w.changed != nil {
		close(w.changed)
	}
	w.changed = make(chan struct{})
}

func (w *watcher) serve() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.server != nil {
		return nil
	}
	ln, err := listenWatch()
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", w.servePage)
	mux.HandleFunc("GET /stream", w.serveStream)
	w.server = &http.Server{Handler: localOnly(mux), ReadHeaderTimeout: 5 * time.Second}
	w.port = ln.Addr().(*net.TCPAddr).Port
	if w.changed == nil {
		w.changed = make(chan struct{})
	}
	go w.server.Serve(ln)
	return nil
}

// localOnly refuses requests that name another host, so a web page cannot
// reach the watch server through DNS rebinding.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		ok := localHost(r.Host)
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			ok = ok && err == nil && localHost(u.Host)
		}
		if !ok {
			http.Error(rw, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(rw, r)
	})
}

// localHost reports whether a host, with or without a port, is a loopback name.
func localHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = "[" + h + "]"
		if !strings.Contains(h, ":") {
			host = h
		}
	}
	return host == "localhost" || host == "127.0.0.1" || host == "[::1]"
}

// close stops watching and the page server.
func (w *watcher) close() {
	w.halt()
	w.mu.Lock()
	server := w.server
	w.mu.Unlock()
	if server != nil {
		server.Close()
	}
}

// url is the page address once the server runs, and empty before.
func (w *watcher) url() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.server == nil {
		return ""
	}
	return fmt.Sprintf("http://localhost:%d/", w.port)
}

// notice is the dashboard text while a session is watched.
func (w *watcher) notice() string {
	w.mu.Lock()
	watched, label, stuck := w.session != nil, w.label, w.stuck
	w.mu.Unlock()
	switch {
	case watched && stuck != "":
		return fmt.Sprintf("Watching %s at %s. %s may still be at watch size", label, w.url(), stuck)
	case watched:
		return fmt.Sprintf("Watching %s at %s", label, w.url())
	case stuck != "":
		return fmt.Sprintf("Could not return %s to low-power mode. It may still be at watch size", stuck)
	}
	return ""
}

// The page reloads itself when watching starts, stops or switches.
func (w *watcher) servePage(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	watched, label, gen := w.session != nil, w.label, w.gen
	w.mu.Unlock()
	body := `<p>Nothing is being watched. Press w on a running session in brocli.</p>`
	if watched {
		body = `<p>Watching ` + html.EscapeString(label) + `</p><img src="/stream" alt="">`
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	rw.Header().Set("X-Watch", strconv.Itoa(gen))
	fmt.Fprintf(rw, `<!doctype html><meta charset="utf-8"><title>brocli watch</title>
<style>body{margin:0;background:#111;color:#ddd;font:14px sans-serif;text-align:center}img{max-width:100%%}</style>
%s
<script>setInterval(()=>fetch("/",{method:"HEAD",cache:"no-store"}).then(r=>{if(r.headers.get("X-Watch")!=="%d")location.reload()}).catch(()=>{}),2000)</script>
`, body, gen)
}

func (w *watcher) serveStream(rw http.ResponseWriter, r *http.Request) {
	parts := multipart.NewWriter(rw)
	rw.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+parts.Boundary())
	rw.Header().Set("Cache-Control", "no-store")
	rw.WriteHeader(http.StatusOK)
	flush := http.NewResponseController(rw).Flush
	flush()
	sent := 0
	for {
		w.mu.Lock()
		frame, seq, changed := w.frame, w.seq, w.changed
		w.mu.Unlock()
		if frame != nil && seq != sent {
			part, err := parts.CreatePart(textproto.MIMEHeader{
				"Content-Type":   {"image/jpeg"},
				"Content-Length": {strconv.Itoa(len(frame))},
			})
			if err == nil {
				_, err = part.Write(frame)
			}
			if err == nil {
				err = flush()
			}
			if err != nil {
				return
			}
			sent = seq
		}
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}
