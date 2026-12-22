package sysinfo

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ypanel/shared/dto"
)

const gpuSampleEvery = 10 * time.Second

// GPU probing runs separately from CPU sampling and request handlers. The snapshot is immutable
// once published, so concurrent overview, history and alert requests reuse one device scan.
func (c *Collector) sampleGPUs(ctx context.Context) {
	if runtime.GOOS != "linux" {
		return
	}
	t := time.NewTicker(gpuSampleEvery)
	defer t.Stop()
	for ctx.Err() == nil {
		devices := collectGPUs(ctx, "/sys/bus/pci/devices", queryNvidia)
		if ctx.Err() != nil {
			return
		}
		c.gpus.Store(&dto.GPUSnapshot{CollectedAt: time.Now(), Devices: devices})
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

var pciAddressPattern = regexp.MustCompile(`^([0-9a-f]{4,8}):([0-9a-f]{2}:[0-9a-f]{2}\.[0-7])$`)

func gpuPCIAddress(raw string) string {
	m := pciAddressPattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(raw)))
	if m == nil {
		return ""
	}
	domain, _ := strconv.ParseUint(m[1], 16, 32)
	return fmt.Sprintf("%04x:%s", domain, m[2])
}

func collectGPUs(ctx context.Context, pciRoot string, query func(context.Context) ([]byte, error)) []dto.GPUDevice {
	entries, scanErr := os.ReadDir(pciRoot)
	devices := make(map[string]dto.GPUDevice)
	probeNvidia := scanErr != nil
	for _, e := range entries {
		addr := gpuPCIAddress(e.Name())
		if addr == "" {
			continue
		}
		dir := filepath.Join(pciRoot, e.Name())
		vendor := gpuAttr(dir, "vendor")
		class, err := strconv.ParseUint(strings.TrimPrefix(gpuAttr(dir, "class"), "0x"), 16, 24)
		if err != nil || class>>16 != 0x03 {
			// Some NVIDIA compute-only devices don't use the VGA/3D display class.
			probeNvidia = probeNvidia || vendor == "0x10de" && gpuDriver(dir) == "nvidia"
			continue
		}
		d := dto.GPUDevice{PCIAddress: addr, Name: gpuName(dir, vendor), Driver: gpuDriver(dir)}
		if vendor == "0x10de" && (d.Driver == "" || d.Driver == "nvidia") {
			probeNvidia = true
		}
		d.Utilization = gpuFloat(gpuAttr(dir, "gpu_busy_percent"), 1, 0, 100)
		d.MemoryTotal = gpuMemory(gpuAttr(dir, "mem_info_vram_total"), 1)
		d.MemoryUsed = gpuMemory(gpuAttr(dir, "mem_info_vram_used"), 1)
		d.Temperature, d.Power = gpuSensors(dir)
		devices[addr] = d
	}
	if probeNvidia && query != nil {
		if out, err := query(ctx); err == nil {
			for _, d := range parseNvidiaGPUs(out) {
				prev := devices[d.PCIAddress]
				if prev.Driver != "" && prev.Driver != "nvidia" {
					continue
				}
				if d.Name == "" {
					d.Name = prev.Name
					if d.Name == "" {
						d.Name = "NVIDIA"
					}
				}
				d.Utilization = firstMetric(d.Utilization, prev.Utilization)
				d.MemoryTotal = firstMetric(d.MemoryTotal, prev.MemoryTotal)
				d.MemoryUsed = firstMetric(d.MemoryUsed, prev.MemoryUsed)
				d.Temperature = firstMetric(d.Temperature, prev.Temperature)
				d.Power = firstMetric(d.Power, prev.Power)
				devices[d.PCIAddress] = d
			}
		}
	}
	out := make([]dto.GPUDevice, 0, len(devices))
	for _, d := range devices {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b dto.GPUDevice) int { return strings.Compare(a.PCIAddress, b.PCIAddress) })
	return out
}

func firstMetric[T any](primary, fallback *T) *T {
	if primary != nil {
		return primary
	}
	return fallback
}

func gpuAttr(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func gpuDriver(dir string) string {
	if link, err := os.Readlink(filepath.Join(dir, "driver")); err == nil {
		return filepath.Base(link)
	}
	return ""
}

func gpuName(dir, vendor string) string {
	if product := gpuAttr(dir, "product_name"); product != "" {
		return product
	}
	brand := "PCI GPU"
	switch vendor {
	case "0x1002":
		brand = "AMD"
	case "0x10de":
		brand = "NVIDIA"
	case "0x8086":
		brand = "Intel"
	}
	if id := strings.TrimPrefix(gpuAttr(dir, "device"), "0x"); id != "" {
		return fmt.Sprintf("%s [%s:%s]", brand, strings.TrimPrefix(vendor, "0x"), id)
	}
	return brand
}

func gpuSensors(dir string) (temperature, power *float64) {
	entries, _ := os.ReadDir(filepath.Join(dir, "hwmon"))
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "hwmon") {
			continue
		}
		d := filepath.Join(dir, "hwmon", e.Name())
		temperature = firstMetric(temperature, gpuFloat(gpuAttr(d, "temp1_input"), 1e-3, -100, 250))
		power = firstMetric(power, gpuFloat(gpuAttr(d, "power1_average"), 1e-6, 0, math.MaxFloat64))
		if power == nil {
			power = gpuFloat(gpuAttr(d, "power1_input"), 1e-6, 0, math.MaxFloat64)
		}
	}
	return temperature, power
}

func gpuFloat(raw string, scale, min, max float64) *float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	v *= scale
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < min || v > max {
		return nil
	}
	return &v
}

func gpuMemory(raw string, scale uint64) *uint64 {
	v, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || v > math.MaxUint64/scale {
		return nil
	}
	v *= scale
	return &v
}

func queryNvidia(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=pci.bus_id,name,utilization.gpu,memory.total,memory.used,temperature.gpu,power.draw", "--format=csv,noheader,nounits")
	cmd.WaitDelay = 250 * time.Millisecond
	var out gpuCommandBuffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.buf.Bytes(), nil
}

// A named field avoids promoting bytes.Buffer.ReadFrom, which would bypass Write via io.Copy.
type gpuCommandBuffer struct{ buf bytes.Buffer }

func (b *gpuCommandBuffer) Write(p []byte) (int, error) {
	if len(p) > 64*1024-b.buf.Len() {
		return 0, errors.New("GPU query output exceeds limit")
	}
	return b.buf.Write(p)
}

func parseNvidiaGPUs(out []byte) []dto.GPUDevice {
	r := csv.NewReader(bytes.NewReader(out))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = 7
	var devices []dto.GPUDevice
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			continue
		}
		addr := gpuPCIAddress(row[0])
		if addr == "" {
			continue
		}
		name := strings.TrimSpace(row[1])
		if name == "N/A" || name == "[N/A]" || name == "[Not Supported]" {
			name = ""
		}
		devices = append(devices, dto.GPUDevice{
			PCIAddress: addr, Name: name, Driver: "nvidia",
			Utilization: gpuFloat(row[2], 1, 0, 100),
			MemoryTotal: gpuMemory(row[3], 1024*1024),
			MemoryUsed:  gpuMemory(row[4], 1024*1024),
			Temperature: gpuFloat(row[5], 1, -100, 250),
			Power:       gpuFloat(row[6], 1, 0, math.MaxFloat64),
		})
	}
	return devices
}
