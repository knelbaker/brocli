package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/systeminfo"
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

func (logs sessionLog) checkWebGPU(parent context.Context, allowSoftware bool) error {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	status, err := chromedp.Run(ctx, chromedp.Evaluate[string](webGPUProbe, chromedp.EvalAwaitPromise))
	if err != nil {
		status = "unknown (probe timed out or page changed)"
	}
	if !allowSoftware &&
		(strings.HasPrefix(status, "ready (fallback adapter)") || strings.Contains(strings.ToLower(status), "swiftshader")) {
		logs.reportGPU(parent)
		return fmt.Errorf("WebGPU selected a software adapter (%s). Check GPU access with vulkaninfo --summary", status)
	}
	if !strings.HasPrefix(status, "ready (") {
		logs.reportGPU(parent)
		return fmt.Errorf("WebGPU: %s", status)
	}
	logs.out.Println("WebGPU:", status)
	return nil
}

func (logs sessionLog) reportGPU(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	info, err := chromedp.CallBrowser(ctx, systeminfo.GetInfo, cdp.Empty{})
	if err != nil || info.GPU == nil {
		return
	}
	var attrs struct {
		Renderer string `json:"glRenderer"`
	}
	var features struct {
		WebGPU string `json:"webgpu"`
		Vulkan string `json:"vulkan"`
	}
	if json.Unmarshal(info.GPU.AuxAttributes, &attrs) == nil {
		logs.err.Printf("Chromium GL renderer: %q\n", attrs.Renderer)
	}
	if json.Unmarshal(info.GPU.FeatureStatus, &features) == nil {
		logs.err.Printf("Chromium GPU status: WebGPU=%q Vulkan=%q\n", features.WebGPU, features.Vulkan)
	}
}
