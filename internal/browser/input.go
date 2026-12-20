package browser

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"roblox-cli/internal/actions"
)

// ErrNotWebPlay means an action was refused because the page is not the
// Web Play client, such as a login or error page.
var ErrNotWebPlay = errors.New("page is not Roblox Web Play")

const webPlayOrigin = "https://play.roblox.com"

// Perform sends an action's key presses and clicks to the page in ctx as
// trusted input, the same way as the keep-alive click. It returns when the
// action finishes or ctx ends. Keys and mouse buttons it left pressed are
// always released, even after cancellation.
func Perform(ctx context.Context, a actions.Action) error {
	return perform(ctx, a, webPlayOrigin)
}

func perform(ctx context.Context, a actions.Action, origin string) error {
	page, err := chromedp.Run(ctx, chromedp.Evaluate[string](`location.origin`))
	if err != nil {
		return fmt.Errorf("cannot read page: %w", err)
	}
	if page != origin {
		return ErrNotWebPlay
	}
	in := inputState{held: map[rune]bool{}}
	defer in.release(ctx)
	for i, step := range a.Steps {
		if err := in.do(ctx, step); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return nil
}

type inputState struct {
	held    map[rune]bool
	pressed input.MouseButton
}

func (in *inputState) do(ctx context.Context, step actions.Step) error {
	switch step.Kind {
	case actions.Press:
		return sendKeys(ctx, kb.Encode(actions.Keys[step.Key]))
	case actions.Down:
		r := actions.Keys[step.Key]
		events := kb.Encode(r)
		in.held[r] = true
		return sendKeys(ctx, events[:len(events)-1])
	case actions.Up:
		r := actions.Keys[step.Key]
		events := kb.Encode(r)
		delete(in.held, r)
		return sendKeys(ctx, events[len(events)-1:])
	case actions.Wait:
		select {
		case <-time.After(step.Duration):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	case actions.Click:
		size, err := chromedp.Run(ctx, chromedp.Evaluate[[]float64](`[innerWidth, innerHeight]`))
		if err != nil || len(size) != 2 {
			return errors.New("cannot read window size")
		}
		x, y := step.X*size[0], step.Y*size[1]
		if step.Pixels {
			if step.X >= size[0] || step.Y >= size[1] {
				return fmt.Errorf("click %gpx %gpx is outside the %gx%g window", step.X, step.Y, size[0], size[1])
			}
			x, y = step.X, step.Y
		}
		button := input.MouseButton(step.Button)
		in.pressed = button
		err = chromedp.Do(ctx, chromedp.MouseClickXY(x, y, chromedp.ButtonType(button)))
		if err == nil {
			in.pressed = ""
		}
		return err
	case actions.Type:
		for _, r := range step.Text {
			if err := sendKeys(ctx, kb.Encode(r)); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.New("unknown step")
}

func sendKeys(ctx context.Context, events []*input.DispatchKeyEventParams) error {
	for _, e := range events {
		if _, err := chromedp.Call(ctx, input.DispatchKeyEvent, *e); err != nil {
			return err
		}
	}
	return nil
}

// release lifts anything still pressed. It outlives ctx's cancellation so a
// cancelled hold doesn't leave a key down, but gives up once the page is gone.
func (in *inputState) release(ctx context.Context) {
	if len(in.held) == 0 && in.pressed == "" {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	for r := range in.held {
		events := kb.Encode(r)
		sendKeys(cleanup, events[len(events)-1:])
	}
	if in.pressed != "" {
		chromedp.Do(cleanup, chromedp.MouseEvent(input.DispatchMouseEventTypeMouseReleased, 0, 0, chromedp.ButtonType(in.pressed)))
	}
}
