package sysinfo

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ypanel/shared/dto"
)

func fakeGPU(t *testing.T, root, address, driver string, attrs map[string]string) {
	t.Helper()
	dir := filepath.Join(root, address)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if driver != "" {
		if err := os.Symlink(filepath.Join("..", "drivers", driver), filepath.Join(dir, "driver")); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range attrs {
		name := filepath.Join(dir, key)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGPUCollectionMixedDrivers(t *testing.T) {
	root := t.TempDir()
	fakeGPU(t, root, "0000:01:00.0", "nouveau", map[string]string{
		"class": "0x030000", "vendor": "0x10de", "device": "0x1c02", "hwmon/hwmon3/temp1_input": "43500",
	})
	fakeGPU(t, root, "0000:02:00.0", "nvidia", map[string]string{
		"class": "0x030200", "vendor": "0x10de", "hwmon/hwmon0/temp1_input": "45000",
	})
	fakeGPU(t, root, "0000:03:00.0", "amdgpu", map[string]string{
		"class": "0x030000", "vendor": "0x1002", "product_name": "AMD Radeon Fixture",
		"gpu_busy_percent": "0", "mem_info_vram_total": "2147483648", "mem_info_vram_used": "0", "hwmon/hwmon1/power1_average": "22500000",
	})
	fakeGPU(t, root, "0000:04:00.0", "i915", map[string]string{"class": "0x038000", "vendor": "0x8086"})
	fakeGPU(t, root, "0000:04:00.1", "snd_hda_intel", map[string]string{"class": "0x040300", "vendor": "0x10de"})
	got := collectGPUs(t.Context(), root, func(context.Context) ([]byte, error) {
		return []byte("00000000:02:00.0, NVIDIA Test, 0, 2048, 128, [N/A], 20.0\n" +
			"00000000:01:00.0, must not replace nouveau, 70, 64, 0, 30, 8\n" +
			"bad row\n00010000:05:00.0, \"NVIDIA, headless\", 88, 1024, 64, 31, N/A\n"), nil
	})
	if len(got) != 5 {
		t.Fatalf("dedup, headless and display classes: %+v", got)
	}
	if got[0].Name != "NVIDIA [10de:1c02]" || got[0].Driver != "nouveau" || got[0].Temperature == nil || *got[0].Temperature != 43.5 || got[0].Utilization != nil {
		t.Fatalf("nouveau fallback: %+v", got[0])
	}
	if got[1].Name != "NVIDIA Test" || got[1].Utilization == nil || *got[1].Utilization != 0 ||
		got[1].MemoryUsed == nil || *got[1].MemoryUsed != 128<<20 || got[1].Temperature == nil || *got[1].Temperature != 45 {
		t.Fatalf("nvidia merge / MiB conversion: %+v", got[1])
	}
	if got[2].Name != "AMD Radeon Fixture" || got[2].Power == nil || *got[2].Power != 22.5 || got[2].MemoryUsed == nil || *got[2].MemoryUsed != 0 {
		t.Fatalf("amdgpu sysfs: %+v", got[2])
	}
	if got[3].Driver != "i915" || got[3].MemoryTotal != nil || got[4].PCIAddress != "10000:05:00.0" || got[4].Name != "NVIDIA, headless" {
		t.Fatalf("Intel and headless device records: %+v", got[3:])
	}
}

func TestGPUCollectionDegradesWithoutTools(t *testing.T) {
	root := t.TempDir()
	empty := collectGPUs(t.Context(), root, func(context.Context) ([]byte, error) {
		t.Fatal("no NVIDIA PCI device should not spawn nvidia-smi")
		return nil, nil
	})
	if empty == nil || len(empty) != 0 {
		t.Fatalf("expected explicit empty list, got %+v", empty)
	}
	fakeGPU(t, root, "0000:09:00.0", "nvidia", map[string]string{"class": "0x030200", "vendor": "0x10de", "gpu_busy_percent": "NaN"})
	devices := collectGPUs(t.Context(), root, func(context.Context) ([]byte, error) { return nil, errors.New("tool unavailable") })
	if len(devices) != 1 || devices[0].Driver != "nvidia" || devices[0].Utilization != nil {
		t.Fatalf("failed vendor query must retain PCI identity: %+v", devices)
	}
	devices = parseNvidiaGPUs([]byte("00000000:0a:00.0, GPU, 0, [N/A], 0, Inf, [Not Supported]\n"))
	blob, err := json.Marshal(&dto.SystemOverview{GPU: &dto.GPUSnapshot{Devices: devices}})
	if err != nil || !strings.Contains(string(blob), `"utilization":0,"memoryUsed":0`) || strings.Contains(string(blob), `"temperature"`) {
		t.Fatalf("unknown metrics must not be zeros: %s, %v", blob, err)
	}
}

func TestGPUCommandTimeoutAndOutputCap(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux shell fixtures")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	bin := filepath.Join(dir, "nvidia-smi")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 20\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := queryNvidia(ctx); err == nil || time.Since(start) > time.Second {
		t.Fatalf("GPU probe not canceled promptly: %s, %v", time.Since(start), err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec head -c 100000 /dev/zero\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := queryNvidia(t.Context()); err == nil {
		t.Fatal("oversized host command output was accepted")
	}
}
