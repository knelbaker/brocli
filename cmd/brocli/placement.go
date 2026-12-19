package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Prefer NVIDIA devices by PCI address, since matching by vendor/device ID
// cannot distinguish identical cards. Leave manual driver choices alone.
func gpuPreferences() []string {
	for _, key := range []string{"DRI_PRIME", "MESA_VK_DEVICE_SELECT", "NODEVICE_SELECT", "__NV_PRIME_RENDER_OFFLOAD", "VK_ICD_FILENAMES", "VK_DRIVER_FILES", "NVIDIA_VISIBLE_DEVICES"} {
		if _, set := os.LookupEnv(key); set {
			return nil
		}
	}
	return nvidiaDevices("/sys/bus/pci/devices")
}

func nvidiaDevices(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var devices []string
	for _, e := range entries {
		base := filepath.Join(dir, e.Name())
		driver, _ := os.Readlink(filepath.Join(base, "driver"))
		if filepath.Base(driver) != "nvidia" {
			continue
		}
		class, _ := os.ReadFile(filepath.Join(base, "class"))
		if strings.HasPrefix(string(class), "0x03") {
			devices = append(devices, "pci-"+strings.NewReplacer(":", "_", ".", "_").Replace(e.Name()))
		}
	}
	if len(devices) < 2 {
		return nil
	}
	return devices
}

// Called under the pool lock, once per new shared browser.
func (p *browserPool) preference(mode string) string {
	if len(p.devices) == 0 || mode == "swiftshader" || mode == "0" {
		return ""
	}
	device := p.devices[p.nextDevice]
	p.nextDevice = (p.nextDevice + 1) % len(p.devices)
	return device
}
