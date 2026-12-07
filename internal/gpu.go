package internal

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	gpuDebugOnce sync.Once
	smiErrOnce   sync.Once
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
			"/usr/nvidia/bin/nvidia-smi",
			"/usr/lib/nvidia/bin/nvidia-smi",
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
	out := nvidiaGPUs()
	// offset AMD indices so they never collide with NVIDIA indices
	amd := amdGPUs(sysRoot)
	for i := range amd {
		amd[i].Index += len(out)
	}
	out = append(out, amd...)
	gpuDebugOnce.Do(func() { logGPUDetection(sysRoot, len(out)) })
	return out
}

// logGPUDetection prints a one-shot summary of what the GPU collectors can
// see, to make "no GPU detected" reports diagnosable.
func logGPUDetection(sysRoot string, detected int) {
	smi := findNvidiaSMI()
	cards, _ := filepath.Glob(sysRoot + "/class/drm/card[0-9]*")
	var vendors []string
	for _, card := range cards {
		if v, err := os.ReadFile(card + "/device/vendor"); err == nil {
			vendors = append(vendors, strings.TrimSpace(string(v)))
		}
	}
	log.Printf("gpu detect: nvidia-smi=%q drm-cards=%v vendors=%v detected=%d", smi, cards, vendors, detected)
	if smi == "" {
		if _, err := os.Stat("/dev/nvidia0"); err == nil {
			log.Printf("gpu: /dev/nvidia0 exists but nvidia-smi not found — " +
				"in Docker, run with docker-compose.gpu.yml (requires nvidia-container-toolkit)")
		}
	}
}

// Two query variants: the full one, plus a minimal fallback for older
// drivers that reject unknown query fields (the whole call then fails).
const (
	nvQueryFull = "index,name,utilization.gpu,memory.used,memory.total,temperature.gpu,fan.speed,power.draw,power.limit"
	nvQueryMin  = "index,name,utilization.gpu,memory.used,memory.total,temperature.gpu"
)

func runNvidiaSMI(bin, query string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--query-gpu="+query, "--format=csv,noheader,nounits")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	raw, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

func nvidiaGPUs() []GPU {
	bin := findNvidiaSMI()
	if bin == "" {
		return nil
	}
	lines, err := runNvidiaSMI(bin, nvQueryFull)
	if err != nil {
		fallback, err2 := runNvidiaSMI(bin, nvQueryMin)
		if err2 != nil {
			smiErrOnce.Do(func() {
				log.Printf("gpu: nvidia-smi failed (full: %v; minimal: %v)", err, err2)
			})
			return nil
		}
		lines = fallback
	}
	var out []GPU
	for _, line := range lines {
		f := splitCSV(line)
		if len(f) < 6 {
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
			FanPct:      -1,
			FanRPM:      -1,
			PowerW:      -1,
			PowerLimitW: -1,
		}
		if len(f) >= 9 {
			g.FanPct = parseFloat(f[6])
			g.PowerW = parseFloat(f[7])
			g.PowerLimitW = parseFloat(f[8])
			if g.FanPct == 0 {
				g.FanPct = -1 // passive cooling / unknown
			}
			if g.PowerW < 0 {
				g.PowerW = -1
			}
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
