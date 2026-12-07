package internal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	nvidiaOnce sync.Once
	nvidiaPath string
)

func findNvidiaSMI() string {
	nvidiaOnce.Do(func() {
		for _, p := range []string{
			"/usr/bin/nvidia-smi",
			"/usr/lib/wsl/lib/nvidia-smi",
			"/usr/local/nvidia/bin/nvidia-smi",
		} {
			if _, err := os.Stat(p); err == nil {
				nvidiaPath = p
				return
			}
		}
		if p, err := exec.LookPath("nvidia-smi"); err == nil {
			nvidiaPath = p
		}
	})
	return nvidiaPath
}

func collectGPU(sysRoot string) []GPU {
	var out []GPU
	out = append(out, nvidiaGPUs()...)
	out = append(out, amdGPUs(sysRoot)...)
	return out
}

func nvidiaGPUs() []GPU {
	bin := findNvidiaSMI()
	if bin == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	q := "--query-gpu=index,name,utilization.gpu,memory.used,memory.total,temperature.gpu,fan.speed,power.draw,power.limit"
	cmd := exec.CommandContext(ctx, bin, q, "--format=csv,noheader,nounits")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	raw, err := cmd.Output()
	if err != nil {
		return nil
	}
	var out []GPU
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		f := splitCSV(line)
		if len(f) < 9 {
			continue
		}
		g := GPU{
			Index:       parseInt(f[0]),
			Name:        strings.TrimSpace(f[1]),
			Vendor:      "nvidia",
			UtilPct:     clamp(parseFloat(f[2]), 0, 100),
			MemUsedMB:   parseFloat(f[3]),
			MemTotalMB:  parseFloat(f[4]),
			TempC:       parseFloat(f[5]),
			FanPct:      parseFloat(f[6]),
			PowerW:      parseFloat(f[7]),
			PowerLimitW: parseFloat(f[8]),
		}
		if g.FanPct == 0 {
			g.FanPct = -1 // passive cooling / unknown
		}
		if g.MemTotalMB > 0 {
			g.MemUtilPct = clamp(g.MemUsedMB/g.MemTotalMB*100, 0, 100)
		}
		out = append(out, g)
	}
	return out
}

func splitCSV(line string) []string {
	var out []string
	for _, p := range strings.Split(line, ",") {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func amdGPUs(sysRoot string) []GPU {
	cards, err := filepath.Glob(sysRoot + "/class/drm/card[0-9]*/device")
	if err != nil {
		return nil
	}
	var out []GPU
	for i, dev := range cards {
		vendor, err := os.ReadFile(dev + "/vendor")
		if err != nil || strings.TrimSpace(string(vendor)) != "0x1002" {
			continue // not AMD (or virtual)
		}
		g := GPU{Index: i, Vendor: "amd", FanPct: -1, FanRPM: -1, PowerW: -1, PowerLimitW: -1}
		// AMD GPUs don't expose a product name in sysfs; identify by DRM card
		if p, err := os.ReadFile(dev + "/product_name"); err == nil {
			g.Name = strings.TrimSpace(string(p))
		} else {
			g.Name = "AMD GPU"
		}
		if p, err := os.ReadFile(dev + "/gpu_busy_percent"); err == nil {
			g.UtilPct = clamp(parseFloat(string(p)), 0, 100)
		}
		used, e1 := os.ReadFile(dev + "/mem_info_vram_used")
		total, e2 := os.ReadFile(dev + "/mem_info_vram_total")
		if e1 == nil {
			g.MemUsedMB = round1(parseFloat(string(used)) / 1e6)
		}
		if e2 == nil {
			g.MemTotalMB = round1(parseFloat(string(total)) / 1e6)
			if g.MemTotalMB > 0 {
				g.MemUtilPct = clamp(g.MemUsedMB/g.MemTotalMB*100, 0, 100)
			}
		}
		// hwmon under the device dir: temps + fans + power
		if hwmons, err := filepath.Glob(dev + "/hwmon/hwmon*"); err == nil {
			for _, h := range hwmons {
				if t, err := os.ReadFile(h + "/temp1_input"); err == nil {
					g.TempC = round1(parseFloat(string(t)) / 1000)
				}
				if p, err := os.ReadFile(h + "/power1_average"); err == nil {
					g.PowerW = round1(parseFloat(string(p)) / 1e6)
				}
				if pl, err := os.ReadFile(h + "/power1_cap"); err == nil {
					g.PowerLimitW = round1(parseFloat(string(pl)) / 1e6)
				}
				if f, err := os.ReadFile(h + "/fan1_input"); err == nil {
					g.FanRPM = parseFloat(string(f))
				}
			}
		}
		out = append(out, g)
	}
	return out
}
