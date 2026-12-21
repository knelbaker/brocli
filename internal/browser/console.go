package browser

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"time"

	cdplog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// consoleLine is one message from a tab's console: a console.* call, an
// uncaught exception, or a browser log entry (network errors, warnings).
type consoleLine struct {
	at     time.Time
	source string // "page", or "worker <file>"
	level  string // log, info, warning, error, exception, ...
	text   string
}

// watchConsole calls emit with the console output of the tab in ctx until
// ctx ends: its console.* calls, uncaught exceptions, and browser log
// entries. Chrome reports a dedicated worker's console output to the page as
// log entries from source "worker", so workers are included. emit may be
// called from several goroutines at once.
func watchConsole(ctx context.Context, emit func(consoleLine)) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() {
		for ev, err := range chromedp.Events(ctx, runtime.ConsoleAPICalled) {
			if err != nil {
				return
			}
			emit(consoleLine{at: cdpTime(ev.Timestamp), source: "page", level: string(ev.Type), text: consoleText(ev.Args)})
		}
	})
	wg.Go(func() {
		for ev, err := range chromedp.Events(ctx, runtime.ExceptionThrown) {
			if err != nil {
				return
			}
			emit(consoleLine{at: cdpTime(ev.Timestamp), source: "page", level: "exception", text: exceptionText(ev.ExceptionDetails)})
		}
	})
	wg.Go(func() {
		for ev, err := range chromedp.Events(ctx, cdplog.EntryAdded) {
			if err != nil {
				return
			}
			if e := ev.Entry; e != nil {
				emit(logEntryLine(e))
			}
		}
	})
}

// logEntryLine converts a browser log entry. A worker's console call keeps
// its text as is, so [LIFECYCLE] lines from a worker parse the same way.
func logEntryLine(e *cdplog.Entry) consoleLine {
	l := consoleLine{at: cdpTime(e.Timestamp), level: string(e.Level), text: e.Text}
	if e.Source == cdplog.EntrySourceWorker {
		l.source = "worker"
		if e.URL != "" {
			l.source += " " + path.Base(strings.SplitN(e.URL, "?", 2)[0])
		}
		return l
	}
	l.source = "page " + string(e.Source)
	if e.URL != "" {
		l.text += " (" + e.URL + ")"
	}
	return l
}

// cdpTime converts a DevTools timestamp (milliseconds since the epoch).
func cdpTime(ts runtime.Timestamp) time.Time {
	if ts <= 0 {
		return time.Now()
	}
	return time.UnixMilli(0).Add(time.Duration(float64(ts) * float64(time.Millisecond)))
}

func exceptionText(d *runtime.ExceptionDetails) string {
	if d == nil {
		return ""
	}
	if d.Exception != nil && d.Exception.Description != "" {
		return d.Exception.Description
	}
	return d.Text
}

// writeConsole appends l to w as one entry: time, level, source and text,
// with continuation lines indented.
func writeConsole(w io.Writer, l consoleLine) {
	text := strings.ReplaceAll(strings.TrimRight(l.text, "\n"), "\n", "\n    ")
	fmt.Fprintf(w, "%s %-8s %-20s %s\n", l.at.Local().Format("2006-01-02 15:04:05.000"), l.level, "["+l.source+"]", text)
}
