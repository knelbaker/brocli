package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// Probe the loaded page without retaining a second device alongside Web Play.
const webGPUProbe = `(async () => {
	if (!window.isSecureContext) return "unavailable (insecure page)";
	if (!navigator.gpu) return "unavailable (navigator.gpu missing)";
	let adapter;
	try {
		adapter = await navigator.gpu.requestAdapter();
	} catch {
		return "unavailable (adapter request failed)";
	}
	if (!adapter) return "unavailable (no compatible adapter)";
	try {
		const device = await adapter.requestDevice();
		device.destroy();
	} catch {
		return "unavailable (device creation failed)";
	}
	const info = adapter.info;
	const fallback = info?.isFallbackAdapter ?? adapter.isFallbackAdapter;
	const details = [info?.vendor, info?.architecture].filter(Boolean).join(" ");
	return (fallback ? "ready (fallback adapter)" : "ready (device created)") +
		(details ? " — " + details : "");
})()`

func checkWebGPU(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	status, err := chromedp.Run(ctx, chromedp.Evaluate[string](webGPUProbe, chromedp.EvalAwaitPromise))
	if err != nil {
		status = "unknown (probe timed out or page changed)"
	}
	if !strings.HasPrefix(status, "ready (") {
		return fmt.Errorf("WebGPU required for Web Play: %s. Check chrome://gpu in --headed mode", status)
	}
	fmt.Println("WebGPU:", status)
	return nil
}
