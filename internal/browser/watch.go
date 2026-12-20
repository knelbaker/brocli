package browser

import (
	"context"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// frames.js reads this flag on every frame.
const (
	watchFlagOn  = "window.__brocliWatched = true;"
	watchFlagOff = "delete window.__brocliWatched;"
)

// StreamSession sends the screencast of a session's tab until watch ends.
// A low-power session runs at full frame rate and 960x540 meanwhile.
func StreamSession(session, watch context.Context, publish func([]byte)) {
	defer liftLowPower(session)()
	events := chromedp.Events(watch, page.ScreencastFrame)
	_, err := chromedp.Call(watch, page.StartScreencast, page.StartScreencastParams{
		Format: page.StartScreencastFormatJpeg, MaxWidth: 960, MaxHeight: 540,
	})
	if err != nil {
		return
	}
	defer func() {
		stop, done := context.WithTimeout(session, time.Second)
		defer done()
		chromedp.Call(stop, page.StopScreencast, cdp.Empty{})
	}()
	for frame, err := range events {
		if err != nil {
			return
		}
		publish(frame.Data)
		if _, err := chromedp.Call(watch, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: frame.SessionID}); err != nil {
			return
		}
	}
}

// liftLowPower changes only a tab at the low-power viewport, and returns the
// function that puts it back. It is not interrupted when watching stops.
func liftLowPower(session context.Context) func() {
	watch, cancel := context.WithTimeout(session, 5*time.Second)
	defer cancel()
	size, err := chromedp.Run(watch, chromedp.Evaluate[[]int]("[innerWidth, innerHeight]"))
	if err != nil || len(size) != 2 || size[0] != 320 || size[1] != 180 {
		return func() {}
	}
	restore := func(id page.ScriptIdentifier) func() {
		return func() {
			ctx, cancel := context.WithTimeout(session, 2*time.Second)
			defer cancel()
			if id != "" {
				chromedp.Call(ctx, page.RemoveScriptToEvaluateOnNewDocument, page.RemoveScriptToEvaluateOnNewDocumentParams{Identifier: id})
			}
			chromedp.Run(ctx, chromedp.Evaluate[any](watchFlagOff))
			chromedp.Do(ctx, chromedp.EmulateViewport(320, 180))
		}
	}
	if err := chromedp.Do(watch, chromedp.EmulateViewport(960, 540)); err != nil {
		return restore("")
	}
	script, err := chromedp.Call(watch, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: watchFlagOn,
	})
	if err != nil {
		return restore("")
	}
	chromedp.Run(watch, chromedp.Evaluate[any](watchFlagOn))
	return restore(script.Identifier)
}
