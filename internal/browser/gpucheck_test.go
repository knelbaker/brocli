package browser

import (
	"bytes"
	"log"
	"testing"
)

func TestGPUWarnings(t *testing.T) {
	var buf bytes.Buffer
	s := Session{Err: log.New(&buf, "", 0)}
	s.gpuWarnings("[12] Vulkan initialization failed\n[13] Vulkan initialization failed\nWebGPU https://example.com/secret\nDevTools listening on ws://localhost\n[14] VK_ERROR_DEVICE_LOST")
	if got := buf.String(); got != "Chromium: Vulkan initialization failed\nChromium: VK_ERROR_DEVICE_LOST\n" {
		t.Fatal(got)
	}
}
