package browser

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// frames.js reads this flag on every frame. It is true only away from the
// low-power viewport, so putting the viewport back restores the frame cap even
// when removing the flag fails or a flag script is left behind.
const (
	watchFlagOn  = `Object.defineProperty(window, "__brocliWatched", {configurable: true, get: () => innerWidth !== 320});`
	watchFlagOff = "delete window.__brocliWatched;"
)

// undoTimeout bounds each command that puts a session back after watching.
const undoTimeout = 2 * time.Second

// unrestored holds the sessions whose last undo failed, with the flag scripts
// still to remove, so the next watch puts them back even at watch size.
var unrestored sync.Map // context.Context -> []page.ScriptIdentifier

// markUnrestored records a failed undo until the session ends.
func markUnrestored(session context.Context, scripts []page.ScriptIdentifier) {
	unrestored.Store(session, scripts)
	context.AfterFunc(session, func() { unrestored.Delete(session) })
}

// StreamSession sends the screencast of a session's tab until watch ends.
// A low-power session runs at full frame rate and 960x540 meanwhile. It
// returns an error when the session is still open but could not be put back.
func StreamSession(session, watch context.Context, publish func([]byte)) (err error) {
	restore := liftLowPower(session)
	defer func() { err = restore() }() // the undo's result is the only error
	events := chromedp.Events(watch, page.ScreencastFrame)
	if _, err := chromedp.Call(watch, page.StartScreencast, page.StartScreencastParams{
		Format: page.StartScreencastFormatJpeg, MaxWidth: 960, MaxHeight: 540,
	}); err != nil {
		return nil
	}
	defer func() {
		stop, done := context.WithTimeout(session, time.Second)
		defer done()
		chromedp.Call(stop, page.StopScreencast, cdp.Empty{})
	}()
	for frame, err := range events {
		if err != nil {
			return nil
		}
		publish(frame.Data)
		if _, err := chromedp.Call(watch, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: frame.SessionID}); err != nil {
			return nil
		}
	}
	return nil
}

// liftLowPower changes only a tab at the low-power viewport, or one an earlier
// watch failed to put back, and returns the function that puts it back. It is
// not interrupted when watching stops.
func liftLowPower(session context.Context) func() error {
	watch, cancel := context.WithTimeout(session, 5*time.Second)
	defer cancel()
	left, stuck := unrestored.Load(session)
	size, err := chromedp.Run(watch, chromedp.Evaluate[[]int]("[innerWidth, innerHeight]"))
	if !stuck && (err != nil || len(size) != 2 || size[0] != 320 || size[1] != 180) {
		return func() error { return nil }
	}
	scripts, _ := left.([]page.ScriptIdentifier)
	restore := func() error {
		// The viewport first: it alone brings the frame cap back.
		step := func(do func(context.Context) error) error {
			ctx, cancel := context.WithTimeout(session, undoTimeout)
			defer cancel()
			return do(ctx)
		}
		err := step(func(ctx context.Context) error { return chromedp.Do(ctx, chromedp.EmulateViewport(320, 180)) })
		var kept []page.ScriptIdentifier
		for _, id := range scripts {
			e := step(func(ctx context.Context) error {
				_, err := chromedp.Call(ctx, page.RemoveScriptToEvaluateOnNewDocument, page.RemoveScriptToEvaluateOnNewDocumentParams{Identifier: id})
				return err
			})
			if e != nil {
				err, kept = errors.Join(err, e), append(kept, id)
			}
		}
		err = errors.Join(err, step(func(ctx context.Context) error {
			_, err := chromedp.Run(ctx, chromedp.Evaluate[any](watchFlagOff))
			return err
		}))
		if session.Err() != nil {
			return nil
		}
		if err != nil {
			markUnrestored(session, kept)
			return err
		}
		unrestored.Delete(session)
		return nil
	}
	if err := chromedp.Do(watch, chromedp.EmulateViewport(960, 540)); err != nil {
		return restore
	}
	script, err := chromedp.Call(watch, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: watchFlagOn,
	})
	if err != nil {
		return restore
	}
	scripts = append(scripts, script.Identifier)
	chromedp.Run(watch, chromedp.Evaluate[any](watchFlagOn))
	return restore
}
