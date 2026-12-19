package main

import (
	"context"
	"errors"
	"io"
	"log"
	"slices"
	"testing"
)

func TestGPUFallback(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	logs := sessionLog{out: logger, err: logger}
	for _, tc := range []struct {
		name, mode, status          string
		headed, cancel, retry, fail bool
	}{
		{name: "integrated", status: "ready (device created) — intel"},
		{name: "discrete", status: "ready (device created) — nvidia blackwell"},
		{name: "already running software", status: "ready (fallback adapter) — google swiftshader"},
		{name: "missing adapter", status: "unavailable (no compatible adapter)", retry: true},
		{name: "adapter failed", status: "unavailable (adapter request failed)", retry: true},
		{name: "device failed", status: "unavailable (device creation failed)", retry: true},
		{name: "fallback also fails", status: "unavailable (device creation failed)", retry: true, fail: true},
		{name: "cancelled", status: "unavailable (no compatible adapter)", cancel: true, fail: true},
		{name: "headed", status: "unavailable (no compatible adapter)", headed: true, fail: true},
		{name: "explicit hardware", mode: "gles", status: "unavailable (no compatible adapter)", fail: true},
		{name: "reject software", mode: "gles", status: "ready (device created) — google swiftshader", fail: true},
		{name: "explicit software", mode: "swiftshader", status: "ready (fallback adapter) — google swiftshader"},
		{name: "page changed", status: "unknown (probe timed out or page changed)", fail: true},
		{name: "navigation failure", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var modes []string
			err := logs.withGPUFallback(ctx, tc.headed, tc.mode, func(mode string) error {
				modes = append(modes, mode)
				if tc.cancel {
					cancel()
				}
				if len(modes) > 1 && !tc.fail {
					return logs.webGPUStatus("ready (fallback adapter) — google swiftshader", mode == "swiftshader")
				}
				if tc.status == "" {
					return errors.New("navigation failed")
				}
				return logs.webGPUStatus(tc.status, mode == "" || mode == "swiftshader")
			})
			want := []string{tc.mode}
			if tc.retry {
				want = append(want, "swiftshader")
			}
			if !slices.Equal(modes, want) || (err != nil) != tc.fail {
				t.Fatalf("modes=%q err=%v", modes, err)
			}
		})
	}
}
