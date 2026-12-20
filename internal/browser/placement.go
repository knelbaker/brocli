package browser

import (
	"os"
	"path/filepath"
	"strings"
)

// Prefer NVIDIA devices by PCI address, since matching by vendor/device ID
// cannot distinguish identical cards. Leave manual driver choices alone.
// GPUPreferences lists NVIDIA render devices to spread browsers across, or nil
// with fewer than two or when the GPU is chosen manually.
func GPUPreferences() []string {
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
func (p *Pool) preference(mode string) string {
	if len(p.Devices) == 0 || mode == "swiftshader" || mode == "0" {
		return ""
	}
	device := p.Devices[p.nextDevice]
	p.nextDevice = (p.nextDevice + 1) % len(p.Devices)
	return device
}
