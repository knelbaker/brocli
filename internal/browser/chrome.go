package browser

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"runtime"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

//go:embed frames.js
var limitFrames string

//go:embed loops.js
var limitLoops string

func ConfigureLowPower(ctx context.Context) error {
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(320, 180)); err != nil {
		return err
	}
	_, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: limitFrames + limitLoops,
	})
	return err
}

func LowPowerOptions(base []chromedp.ExecAllocatorOption) []chromedp.ExecAllocatorOption {
	return append(base[:len(base):len(base)],
		chromedp.Flag("disable-audio-input", true),
		chromedp.Flag("disable-audio-output", true),
		chromedp.Flag("disable-speech-api", true),
		chromedp.Flag("disable-domain-reliability", true),
		chromedp.Flag("disable-print-preview", true),
	)
}

func BaseOptions(headed bool) []chromedp.ExecAllocatorOption {
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("no-sandbox", false), chromedp.Flag("enable-gpu", true))
	if headed {
		opts = append(opts, chromedp.VisibleWindow)
	}
	if os.Getenv("BROCLI_UNSAFE_WEBGPU") != "0" {
		fmt.Fprintln(os.Stderr, "Warning: experimental WebGPU enabled. Chromium may allow blocked adapters.")
		opts = append(opts, chromedp.Flag("enable-unsafe-webgpu", true))
	}
	return opts
}

const defaultHeadlessBackend = "gles"

func GraphicsOptions(opts []chromedp.ExecAllocatorOption, headed bool, backend string) []chromedp.ExecAllocatorOption {
	// Concurrent sessions share the base flags. Append to a private array.
	opts = opts[:len(opts):len(opts)]
	if backend == "" && runtime.GOOS == "darwin" {
		backend = "0"
	}
	if !headed && backend == "" {
		backend = defaultHeadlessBackend
	}
	switch backend {
	case "0":
		// Let Chromium choose the graphics backend.
	case "swiftshader":
		opts = append(opts,
			chromedp.Flag("use-gl", "angle"),
			chromedp.Flag("use-angle", "swiftshader"),
			chromedp.Flag("use-vulkan", "swiftshader"),
			chromedp.Flag("enable-features", "Vulkan"),
		)
	default:
		opts = append(opts, chromedp.Flag("use-angle", "vulkan"))
		if !headed || backend != "" {
			if backend == "gles" {
				// Request WebGPU compatibility mode through ANGLE's GLES API.
				return append(opts, chromedp.Flag("use-webgpu-adapter", "opengles"),
					chromedp.Flag("force-webgpu-compat", true))
			}
			if backend == "interop" {
				// Keep Chromium's GL compositor while ANGLE uses Vulkan.
				return append(opts, chromedp.Flag("enable-features", "NetworkService,NetworkServiceInProcess,ForceEnableWebGpuInterop"))
			}
			// ANGLE alone can use Vulkan while Chromium's WebGPU path stays off.
			opts = append(opts,
				chromedp.Flag("enable-features", "NetworkService,NetworkServiceInProcess,Vulkan"),
				chromedp.Flag("disable-vulkan-surface", backend != "surface"),
			)
			if backend == "native" {
				opts = append(opts, chromedp.Flag("use-vulkan", "native"))
			}
		}
	}
	return opts
}
