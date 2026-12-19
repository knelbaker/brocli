package main

import (
	"context"
	"time"

	"github.com/chromedp/chromedp"
)

const keepaliveInterval = 15 * time.Minute

// Keep the timer outside the page so reloads and background tab throttling
// don't reset the interval.
func (row *accountRow) keepGameActive(ctx context.Context, click func(context.Context)) {
	ticker := time.NewTicker(keepaliveInterval)
	row.scheduleClick(time.Now().Add(keepaliveInterval))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case tick := <-ticker.C:
			row.scheduleClick(tick.Add(keepaliveInterval))
			attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
			click(attempt)
			cancel()
		}
	}
}

const gameClickTarget = `(() => {
	if (location.origin !== "https://play.roblox.com") return [];
	const x = Math.floor(innerWidth / 2);
	const y = Math.floor(innerHeight / 2);
	return document.elementFromPoint(x, y) instanceof HTMLCanvasElement ? [x, y] : [];
})()`

func (logs sessionLog) clickGame(ctx context.Context) {
	if err := clickCanvas(ctx, gameClickTarget); err != nil && ctx.Err() != context.Canceled {
		logs.err.Println("Could not send Web Play keepalive click.")
	}
}

func clickCanvas(ctx context.Context, target string) error {
	point, err := chromedp.Run(ctx, chromedp.Evaluate[[]float64](target))
	if err == nil && len(point) == 2 {
		err = chromedp.Do(ctx, chromedp.MouseClickXY(point[0], point[1]))
	}
	return err
}
