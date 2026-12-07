package internal

import (
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Collector gathers system metrics from procfs/sysfs. It keeps delta state
// between calls, so Collect must be called at a regular interval.
type Collector struct {
	procRoot     string
	sysRoot      string
	hostnameFile string
	hostRoot     string // optional: host filesystem root bind-mounted into the container

	mu       sync.Mutex
	prevCPU  map[string][2]uint64 // key -> {busy, total} ticks
	prevNet  map[string][2]uint64 // iface -> {rx, tx} bytes
	prevUsed map[string]float64   // mount point -> last used GB (write-rate delta)
	prevProc map[int]uint64       // pid -> utime+stime ticks
	lastAt   time.Time
}

func NewCollector(procRoot, sysRoot, hostnameFile, hostRoot string) *Collector {
	if procRoot == "" {
		procRoot = "/proc"
	}
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	return &Collector{
		procRoot:     procRoot,
		sysRoot:      sysRoot,
		hostnameFile: hostnameFile,
		hostRoot:     hostRoot,
		prevCPU:      map[string][2]uint64{},
		prevNet:      map[string][2]uint64{},
		prevUsed:     map[string]float64{},
		prevProc:     map[int]uint64{},
	}
}

func (c *Collector) Collect() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	dt := now.Sub(c.lastAt).Seconds()
	c.lastAt = now
	if dt <= 0 {
		dt = 1
	}

	snap := Snapshot{
		Time:      now.UnixMilli(),
		Hostname:  c.hostname(),
		UptimeSec: readUptime(c.procRoot),
	}
	snap.CPU = c.collectCPU()
	snap.Mem = collectMem(c.procRoot)
	snap.Disks = c.collectDisks(dt)
	snap.Net = c.collectNet(dt)
	snap.Temps = hwmonSensors(c.sysRoot, "temp")
	snap.Fans = hwmonSensors(c.sysRoot, "fan")
	snap.GPUs = collectGPU(c.sysRoot)
	snap.Procs, snap.ProcCount = c.collectProcs(dt)
	snap.Listeners = c.collectListeners()
	return snap
}

// ---------- CPU ----------

type cpuLine struct {
	key         string
	busy, total uint64
}

func parseProcStat(path string) []cpuLine {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []cpuLine
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 9 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		var total, idle uint64
		for _, v := range f[1:] {
			total += parseUint(v)
		}
		idle = parseUint(f[4]) + parseUint(f[5]) // idle + iowait
		out = append(out, cpuLine{key: f[0], busy: total - idle, total: total})
	}
	return out
}

func (c *Collector) collectCPU() CPUStats {
	var stats CPUStats
	lines := parseProcStat(c.procRoot + "/stat")
	if len(lines) == 0 {
		return stats
	}
	for _, l := range lines {
		pct := deltaPct(c.prevCPU[l.key], l.busy, l.total)
		c.prevCPU[l.key] = [2]uint64{l.busy, l.total}
		if l.key == "cpu" {
			stats.TotalPct = pct
		} else {
			stats.PerCore = append(stats.PerCore, pct)
		}
	}
	stats.Cores = len(stats.PerCore)
	stats.Model, stats.MhzAvg, stats.MhzMax = parseCPUInfo(c.procRoot + "/cpuinfo")
	if la, err := os.ReadFile(c.procRoot + "/loadavg"); err == nil {
		f := strings.Fields(string(la))
		for i := 0; i < 3 && i < len(f); i++ {
			stats.LoadAvg = append(stats.LoadAvg, parseFloat(f[i]))
		}
	}
	return stats
}

// parseCPUInfo extracts the model name and current per-core clocks (MHz)
// from /proc/cpuinfo.
func parseCPUInfo(path string) (model string, mhzAvg, mhzMax float64) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, 0
	}
	var mhzs []float64
	for _, line := range strings.Split(string(data), "\n") {
		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		key, val := strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:])
		switch key {
		case "model name":
			if model == "" {
				model = val
			}
		case "cpu MHz":
			if v := parseFloat(val); v > 0 {
				mhzs = append(mhzs, v)
			}
		}
	}
	if len(mhzs) > 0 {
		sum := 0.0
		for _, v := range mhzs {
			sum += v
			if v > mhzMax {
				mhzMax = v
			}
		}
		mhzAvg = sum / float64(len(mhzs))
	}
	return model, round1(mhzAvg), round1(mhzMax)
}

func deltaPct(prev [2]uint64, busy, total uint64) float64 {
	if prev[1] == 0 || total <= prev[1] {
		return 0
	}
	dTotal := float64(total - prev[1])
	dBusy := float64(busy - prev[0])
	if dTotal <= 0 {
		return 0
	}
	return round1(clamp(dBusy/dTotal*100, 0, 100))
}

// ---------- Memory ----------

func collectMem(procRoot string) MemStats {
	data, err := os.ReadFile(procRoot + "/meminfo")
	if err != nil {
		return MemStats{}
	}
	kb := map[string]float64{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb[strings.TrimSuffix(f[0], ":")] = parseFloat(f[1]) / 1024 // MB
	}
	m := MemStats{
		TotalMB:     kb["MemTotal"],
		AvailableMB: kb["MemAvailable"],
		CachedMB:    kb["Cached"] + kb["SReclaimable"],
		SwapTotalMB: kb["SwapTotal"],
		SwapUsedMB:  kb["SwapTotal"] - kb["SwapFree"],
	}
	m.UsedMB = m.TotalMB - m.AvailableMB
	return m
}

// ---------- Disks ----------

var realFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true,
	"zfs": true, "f2fs": true, "jfs": true, "reiserfs": true, "vfat": true,
	"exfat": true, "ntfs": true, "overlay": true,
}

func (c *Collector) collectDisks(dt float64) []DiskStats {
	// map "major:minor" -> device name for nicer labels (diskstats is
	// global, not namespace-bound, so this is safe from containers)
	nameByMM := map[string]string{}
	if data, err := os.ReadFile(c.procRoot + "/diskstats"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 3 {
				continue
			}
			nameByMM[f[0]+":"+f[1]] = f[2]
		}
	}

	// usage from mountinfo: skip subpath bind mounts (root != "/") and
	// pseudo filesystems; one entry per device.
	// NOTE: /proc/self/mountinfo is per-mount-namespace — in a container
	// "self" is the container, not the host. With pid:host, PID 1 is the
	// host's init, so /proc/1/mountinfo gives the host's real mount table.
	seenDev := map[string]bool{}
	type mount struct{ dev, mountPt, fsType string }
	var mounts []mount
	data, err := os.ReadFile(c.procRoot + "/1/mountinfo")
	if err != nil {
		data, err = os.ReadFile(c.procRoot + "/self/mountinfo") // fallback
	}
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 7 {
				continue
			}
			root, mntPt := f[3], f[4]
			// fstype comes after the "-" separator
			sep := -1
			for i, v := range f {
				if v == "-" {
					sep = i
					break
				}
			}
			if sep < 0 || sep+1 >= len(f) {
				continue
			}
			fsType := f[sep+1]
			if !realFS[fsType] || root != "/" || seenDev[f[2]] {
				continue
			}
			mntPt = strings.ReplaceAll(mntPt, `\040`, " ")
			if strings.Contains(mntPt, "/snap/") || strings.HasPrefix(mntPt, "/var/lib/docker") {
				continue
			}
			seenDev[f[2]] = true
			mounts = append(mounts, mount{f[2], mntPt, fsType})
		}
	}

	var out []DiskStats
	for _, m := range mounts {
		devName := nameByMM[m.dev]
		if devName == "" {
			devName = m.fsType + ":" + m.dev // e.g. overlay fs without block device
		}
		ds := DiskStats{Name: devName, Mount: m.mountPt, FSType: m.fsType}
		// statfs host mount points: a bare mountPt would resolve inside the
		// container's mount namespace (or not exist). Try, in order:
		// /proc/1/root (blocked by some kernels), the host-root bind mount,
		// then the bare path (native execution).
		var st fsStat
		var err error
		found := false
		for _, prefix := range []string{c.procRoot + "/1/root", c.hostRoot, ""} {
			if prefix == "" && m.mountPt == "" {
				continue
			}
			st, err = statfsFor(prefix + m.mountPt)
			if err == nil && st.blocks > 0 {
				found = true
				break
			}
		}
		if found {
			gb := float64(st.bsize) / 1e9
			used := float64(st.blocks) - float64(st.bfree)
			if used < 0 {
				used = 0
			}
			usedGB := used * gb
			ds.SizeGB = round1(float64(st.blocks) * gb)
			ds.UsedGB = round1(usedGB)
			ds.UsedPct = clamp(round1(used/float64(st.blocks)*100), 0, 100)
			// approximate write rate from the used-space delta between samples
			// (filesystems don't always account freed space instantly, so this
			// is indicative only; negatives — e.g. deleted files — are clamped)
			if prev, ok := c.prevUsed[m.mountPt]; ok && usedGB > prev {
				ds.WriteMBs = round1((usedGB - prev) * 1024 / dt)
			}
			c.prevUsed[m.mountPt] = usedGB
		}
		out = append(out, ds)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	return out
}

// ---------- Network ----------

// virtualInterfacePrefixes are container/virtual interfaces hidden from the
// dashboard on hosts running Docker/libvirt/etc. Real NICs are unaffected.
var virtualInterfacePrefixes = []string{"veth", "docker", "br-", "virbr", "lxc", "tunl", "sit"}

func isVirtualIface(name string) bool {
	for _, p := range virtualInterfacePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func (c *Collector) collectNet(dt float64) []NetStats {
	data, err := os.ReadFile(c.procRoot + "/net/dev")
	if err != nil {
		return nil
	}
	var out []NetStats
	for _, line := range strings.Split(string(data), "\n") {
		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		f := strings.Fields(line[idx+1:])
		if name == "" || name == "lo" || len(f) < 16 || isVirtualIface(name) {
			continue
		}
		rx, tx := parseUint(f[0]), parseUint(f[8])
		prev := c.prevNet[name]
		c.prevNet[name] = [2]uint64{rx, tx}
		ns := NetStats{Name: name, RxTotal: rx, TxTotal: tx}
		if prev[0] != 0 || prev[1] != 0 {
			ns.RxPS = round1(float64(rx-prev[0]) / dt)
			ns.TxPS = round1(float64(tx-prev[1]) / dt)
		}
		out = append(out, ns)
	}
	return out
}

// ---------- Temperatures & fans (hwmon) ----------

// hwmonSensors walks /sys/class/hwmon and reads sensors whose files start with
// prefix ("temp" or "fan") and end with "_input".
func hwmonSensors(sysRoot, prefix string) []Sensor {
	base := sysRoot + "/class/hwmon"
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []Sensor
	for _, e := range entries {
		dir := base + "/" + e.Name()
		chip := e.Name()
		if data, err := os.ReadFile(dir + "/name"); err == nil {
			chip = strings.TrimSpace(string(data))
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			fn := f.Name()
			if !strings.HasPrefix(fn, prefix) || !strings.HasSuffix(fn, "_input") {
				continue
			}
			raw, err := os.ReadFile(dir + "/" + fn)
			if err != nil {
				continue
			}
			v := parseFloat(strings.TrimSpace(string(raw)))
			unit := "RPM"
			if prefix == "temp" {
				v /= 1000 // millidegrees
				unit = "°C"
			}
			if prefix == "fan" && v <= 0 {
				continue // boards often report 0-RPM headers
			}
			stem := strings.TrimSuffix(fn, "_input")
			label := ""
			if ldata, err := os.ReadFile(dir + "/" + stem + "_label"); err == nil {
				label = strings.TrimSpace(string(ldata))
			}
			name := fn
			if label != "" {
				name = label
			}
			out = append(out, Sensor{Name: name, Chip: chip, Value: round1(v), Unit: unit})
		}
	}
	return out
}

// ---------- Processes ----------

const clkTck = 100 // user HZ on Linux; page size assumed 4KiB for RSS via statm

func (c *Collector) collectProcs(dt float64) ([]Proc, int) {
	entries, err := os.ReadDir(c.procRoot)
	if err != nil {
		return nil, 0
	}
	type cur struct {
		name, state string
		ticks       uint64
		rssKB       float64
		threads     int
	}
	seen := map[int]cur{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid := parseInt(e.Name())
		if pid <= 0 {
			continue
		}
		data, err := os.ReadFile(c.procRoot + "/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(data)
		open, close := strings.Index(s, "("), strings.LastIndex(s, ")")
		if open < 0 || close < open {
			continue
		}
		// fields after ") state ...": utime=field14 -> rest[11], stime=field15 -> rest[12]
		rest := strings.Fields(s[close+2:])
		if len(rest) < 22 {
			continue
		}
		rssKB := 0.0
		if sm, err := os.ReadFile(c.procRoot + "/" + e.Name() + "/statm"); err == nil {
			if f := strings.Fields(string(sm)); len(f) >= 2 {
				rssKB = parseFloat(f[1]) * 4 // pages * 4KiB
			}
		}
		seen[pid] = cur{
			name:    s[open+1 : close],
			state:   rest[0],
			ticks:   parseUint(rest[11]) + parseUint(rest[12]),
			rssKB:   rssKB,
			threads: parseInt(rest[17]),
		}
	}

	procs := make([]Proc, 0, len(seen))
	for pid, p := range seen {
		pc := Proc{PID: pid, Name: p.name, State: p.state, Threads: p.threads, MemMB: round1(p.rssKB / 1024)}
		if prev, ok := c.prevProc[pid]; ok && p.ticks >= prev {
			pc.CPUPct = clamp(round1(float64(p.ticks-prev)/clkTck/dt*100), 0, 100*float64(maxCoresGuess()))
		}
		c.prevProc[pid] = p.ticks
		procs = append(procs, pc)
	}
	for pid := range c.prevProc {
		if _, ok := seen[pid]; !ok {
			delete(c.prevProc, pid)
		}
	}
	sort.Slice(procs, func(i, j int) bool {
		if procs[i].CPUPct != procs[j].CPUPct {
			return procs[i].CPUPct > procs[j].CPUPct
		}
		return procs[i].MemMB > procs[j].MemMB
	})
	count := len(procs)
	if len(procs) > 30 {
		procs = procs[:30]
	}
	return procs, count
}

func maxCoresGuess() int {
	if n := numCPU(); n > 0 {
		return n
	}
	return 1
}

// ---------- helpers ----------

// hostname prefers an explicit hostname file (e.g. the host's /etc/hostname
// mounted into a container) over the local UTS namespace name.
func (c *Collector) hostname() string {
	if c.hostnameFile != "" {
		if data, err := os.ReadFile(c.hostnameFile); err == nil {
			if h := strings.TrimSpace(string(data)); h != "" {
				return h
			}
		}
	}
	host, _ := os.Hostname()
	return host
}

func readUptime(procRoot string) float64 {
	data, err := os.ReadFile(procRoot + "/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(data))
	if len(f) == 0 {
		return 0
	}
	return parseFloat(f[0])
}
