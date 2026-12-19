package main

import (
	"context"
	_ "embed"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

//go:embed frames.js
var limitFrames string

func configureLowPower(ctx context.Context) error {
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(320, 180)); err != nil {
		return err
	}
	_, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: limitFrames,
	})
	return err
}
