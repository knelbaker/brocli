package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeviceRotation(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"0000:04:00.0", "0000:01:00.0"} {
		d := filepath.Join(dir, id)
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/drivers/nvidia", filepath.Join(d, "driver")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "class"), []byte("0x030000\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if id == "0000:04:00.0" && len(nvidiaDevices(dir)) != 0 {
			t.Fatal("single GPU should be unchanged")
		}
	}
	p := browserPool{devices: nvidiaDevices(dir)}
	for _, want := range []string{"pci-0000_01_00_0", "pci-0000_04_00_0", "pci-0000_01_00_0"} {
		if p.preference("swiftshader") != "" || p.preference("0") != "" {
			t.Fatal("unexpected preference")
		}
		if got := p.preference(""); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
func TestProcessUsage(t *testing.T) {
	now := time.Now()
	before := processSample{now, map[int64]float64{1: 1, 2: 4, 3: 5}}
	after := processSample{now.Add(2 * time.Second), map[int64]float64{1: 2, 2: 6, 4: 10}}
	if after.usage(before) != "150%" || after.usage(processSample{}) != "n/a" {
		t.Fatal("incorrect interval CPU")
	}
}
