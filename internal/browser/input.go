package browser

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"roblox-cli/internal/actions"
)

// ErrNotWebPlay means an action was refused because the page is not the
// Web Play client, such as a login or error page.
var ErrNotWebPlay = errors.New("page is not Roblox Web Play")

const webPlayOrigin = "https://play.roblox.com"

//go:embed prelude.js
var prelude string

var worlds atomic.Int64

// Perform runs an action script in the page in ctx and returns when the
// script settles or ctx ends. The script runs in its own isolated world: it
// shares the page's DOM, so it can read the canvas and dispatch events, but
// the page's JavaScript cannot see it. When ctx ends the script is cancelled:
// pending waits reject and held keys are released.
func Perform(ctx context.Context, s actions.Script, logf func(string)) error {
	return perform(ctx, s, logf, webPlayOrigin)
}

// actionLogMu keeps the lines of actions that share a log file whole.
var actionLogMu sync.Mutex

// LogAction writes the start of action name to w and returns logf extended
// to write each line to w too, and a function that writes how the action
// ended. Each record starts with the UTC time.
func LogAction(w io.Writer, name string, logf func(string)) (func(string), func(error)) {
	write := func(text string) {
		actionLogMu.Lock()
		defer actionLogMu.Unlock()
		fmt.Fprintf(w, "%s %s\n", time.Now().UTC().Format("15:04:05.000"), text)
	}
	write("== action " + name + " start")
	lines := func(line string) {
		write(line)
		logf(line)
	}
	return lines, func(err error) { write(fmt.Sprintf("== action end: %v", err)) }
}

func perform(ctx context.Context, s actions.Script, logf func(string), origin string) error {
	at, err := chromedp.Run(ctx, chromedp.Evaluate[string](`location.origin`))
	if err != nil {
		return fmt.Errorf("cannot read page: %w", err)
	}
	if at != origin {
		return ErrNotWebPlay
	}
	n := worlds.Add(1)
	name, binding := fmt.Sprintf("brocli-%d", n), fmt.Sprintf("__brocliLog%d", n)
	// Calls after ctx ends must still reach the page to cancel the script.
	detached := context.WithoutCancel(ctx)
	if _, err := chromedp.Call(ctx, runtime.AddBinding, runtime.AddBindingParams{Name: binding, ExecutionContextName: name}); err != nil {
		return errors.New("cannot set up script logging")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(detached, 2*time.Second)
		defer cancel()
		chromedp.Call(cleanup, runtime.RemoveBinding, runtime.RemoveBindingParams{Name: binding})
	}()
	tree, err := chromedp.Call(ctx, page.GetFrameTree, cdp.Empty{})
	if err != nil {
		return errors.New("cannot read page frames")
	}
	world, err := chromedp.Call(ctx, page.CreateIsolatedWorld, page.CreateIsolatedWorldParams{FrameID: tree.FrameTree.Frame.ID, WorldName: name})
	if err != nil {
		return errors.New("cannot create script world")
	}
	id := world.ExecutionContextID

	// Log lines arrive as events after the call that made them. The listener
	// stops at a marker sent once the script ends, so no line is lost.
	const flushed = "\x00brocli-flushed"
	events, stopEvents := context.WithCancel(detached)
	defer stopEvents()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for ev, err := range chromedp.Events(events, runtime.BindingCalled) {
			if err != nil {
				return
			}
			if ev.Name != binding || ev.ExecutionContextID != id {
				continue
			}
			if ev.Payload == flushed {
				return
			}
			logf(ev.Payload)
		}
	}()
	flush := func() {
		wait, cancel := context.WithTimeout(detached, 2*time.Second)
		defer cancel()
		if evaluate(wait, id, "globalThis["+strconv.Quote(binding)+"]("+strconv.Quote(flushed)+")", "flush") != nil {
			return
		}
		select {
		case <-drained:
		case <-wait.Done():
		}
	}

	if err := evaluate(ctx, id, strings.Replace(prelude, "__LOG__", strconv.Quote(binding), 1), "prelude"); err != nil {
		return fmt.Errorf("cannot load action helpers: %w", err)
	}
	// Keep the script's first line on line 1 so error locations match the file.
	src := "__brocli.run(async (canvas) => {" + s.Source + "\n})\n//# sourceURL=" + s.Name + actions.Ext
	done := make(chan error, 1)
	go func() { done <- evaluate(detached, id, src, s.Name) }()
	select {
	case err := <-done:
		flush()
		return err
	case <-ctx.Done():
	}
	cancel, stop := context.WithTimeout(detached, 2*time.Second)
	defer stop()
	evaluate(cancel, id, "__brocli.cancel()", "cancel")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		// A loop that never awaits blocks the page; it can't be cancelled.
	}
	return ctx.Err()
}

var location = regexp.MustCompile(`[\w.-]+\.js:\d+(:\d+)?`)

// evaluate runs src in the world id and waits for any promise it returns.
func evaluate(ctx context.Context, id runtime.ExecutionContextID, src, name string) error {
	yes := true
	res, err := chromedp.Call(ctx, runtime.Evaluate, runtime.EvaluateParams{
		Expression: src, ContextID: id, AwaitPromise: &yes, ReturnByValue: &yes,
	})
	if err != nil {
		if strings.Contains(err.Error(), "context") || strings.Contains(err.Error(), "Cannot find") {
			return errors.New("page navigated or reloaded; script stopped")
		}
		return err
	}
	if res.ExceptionDetails == nil {
		return nil
	}
	msg := res.ExceptionDetails.Text
	if ex := res.ExceptionDetails.Exception; ex != nil && ex.Description != "" {
		msg = ex.Description
	}
	first, stack, _ := strings.Cut(msg, "\n")
	if strings.Contains(first, "brocli: cancelled") {
		return context.Canceled
	}
	first = strings.TrimPrefix(first, "Uncaught ")
	if at := location.FindString(stack); at != "" && strings.HasPrefix(at, name) {
		first += " at " + at
	}
	return errors.New(first)
}
