package internal

import (
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Listener is one bound socket on the machine.
type Listener struct {
	Proto   string `json:"proto"` // tcp | udp
	Address string `json:"address"`
	Port    int    `json:"port"`
	PID     int    `json:"pid"` // 0 when the owning process is unknown
	Proc    string `json:"proc"`
}

func (c *Collector) collectListeners() []Listener {
	inodeToPID := c.scanSocketInodes()

	var out []Listener
	for _, p := range []struct {
		file, name string
		listenOnly bool
	}{
		{"tcp", "tcp", true},
		{"tcp6", "tcp", true},
		{"udp", "udp", false}, // udp is connectionless: every bound socket counts
		{"udp6", "udp", false},
	} {
		data, err := os.ReadFile(c.procRoot + "/net/" + p.file)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n")[1:] {
			f := strings.Fields(line)
			if len(f) < 10 {
				continue
			}
			if p.listenOnly && f[3] != "0A" { // 0A = TCP_LISTEN
				continue
			}
			idx := strings.LastIndex(f[1], ":")
			if idx < 0 {
				continue
			}
			port, err := strconv.ParseInt(f[1][idx+1:], 16, 32)
			if err != nil {
				continue
			}
			pid := inodeToPID[f[9]]
			l := Listener{
				Proto:   p.name,
				Address: decodeProcIP(f[1][:idx]),
				Port:    int(port),
				PID:     pid,
			}
			if pid > 0 {
				l.Proc = readProcName(c.procRoot, pid)
			}
			out = append(out, l)
		}
	}

	// dedupe identical (proto, address, port, pid) entries — a socket can
	// appear via multiple fds
	seen := map[Listener]bool{}
	deduped := out[:0]
	for _, l := range out {
		key := Listener{l.Proto, l.Address, l.Port, l.PID, l.Proc}
		if seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, l)
	}
	out = deduped

	sort.Slice(out, func(i, j int) bool {
		if out[i].Proto != out[j].Proto {
			return out[i].Proto < out[j].Proto
		}
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Address < out[j].Address
	})
	return out
}

// scanSocketInodes maps "socket:[inode]" inodes to owning PIDs by walking
// /proc/<pid>/fd symlinks.
func (c *Collector) scanSocketInodes() map[string]int {
	out := map[string]int{}
	entries, err := os.ReadDir(c.procRoot)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() || parseInt(e.Name()) <= 0 {
			continue
		}
		fds, err := os.ReadDir(c.procRoot + "/" + e.Name() + "/fd")
		if err != nil {
			continue // permission denied or exited
		}
		for _, fd := range fds {
			target, err := os.Readlink(c.procRoot + "/" + e.Name() + "/fd/" + fd.Name())
			if err != nil {
				continue // fd vanished or permission denied
			}
			// link targets look like "socket:[12345]"
			if strings.HasPrefix(target, "socket:[") && strings.HasSuffix(target, "]") {
				out[target[8:len(target)-1]] = parseInt(e.Name())
			}
		}
	}
	return out
}

func readProcName(procRoot string, pid int) string {
	data, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/comm")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// decodeProcIP converts the hex local-address field of /proc/net/tcp* into a
// printable IP. IPv4 is one little-endian u32; IPv6 is four little-endian u32
// words (bytes swapped within each word, word order preserved).
func decodeProcIP(h string) string {
	switch len(h) {
	case 8:
		b := make([]byte, 4)
		for i := 0; i < 4; i++ {
			v, _ := strconv.ParseUint(h[6-i*2:8-i*2], 16, 8)
			b[i] = byte(v)
		}
		return net.IP(b).String()
	case 32:
		b := make([]byte, 16)
		for i := 0; i < 16; i += 4 {
			for j := 0; j < 4; j++ {
				v, _ := strconv.ParseUint(h[(i+3-j)*2:(i+4-j)*2], 16, 8)
				b[i+j] = byte(v)
			}
		}
		return net.IP(b).String()
	default:
		return h
	}
}
