package engine

import (
	"bufio"
	"os"
	"slices"
	"strconv"
	"strings"
)

// HostResources is the disk and memory use of a host (M19M).
type HostResources struct {
	Disks []DiskUse `json:"disks"`
	// MemTotal and MemAvailable in bytes; 0 when unknown.
	MemTotal     int64   `json:"memTotal,omitempty"`
	MemAvailable int64   `json:"memAvailable,omitempty"`
	MemUsedPct   float64 `json:"memUsedPct,omitempty"`
	// Counters since boot; the hub turns two readings into a rate. 0 = unknown.
	CPUBusy  uint64 `json:"cpuBusy,omitempty"`
	CPUTotal uint64 `json:"cpuTotal,omitempty"`
	// NetRx and NetTx are set only where the host's own interfaces are visible
	// (native or host network).
	NetRx uint64 `json:"netRx,omitempty"`
	NetTx uint64 `json:"netTx,omitempty"`
}

// DiskUse is one file system.
type DiskUse struct {
	Label   string  `json:"label"`
	Path    string  `json:"path"`
	Total   int64   `json:"total"`
	Free    int64   `json:"free"`
	UsedPct float64 `json:"usedPct"`
}

// Resources reads the disks Moorage uses (the container's root holds Docker's data in
// a container; the stacks and data folders are bind mounts of the host) and
// /proc/meminfo. File systems seen twice are reported once.
func (e *Engine) Resources() *HostResources {
	r := &HostResources{Disks: []DiskUse{}}
	seen := map[[2]int64]bool{}
	candidates := []struct{ label, path string }{
		{"System / Docker data", "/"},
		{"Stacks folder", e.PrimaryStacksDir()},
		{"Moorage data", e.cfg.DataDir},
	}
	for _, dir := range e.ManagedStacksDirs() {
		if dir != e.PrimaryStacksDir() {
			candidates = append(candidates, struct{ label, path string }{"Stacks (" + dir + ")", dir})
		}
	}
	for _, d := range candidates {
		if d.path == "" {
			continue
		}
		total, free := diskTotalFree(d.path)
		if total <= 0 {
			continue
		}
		key := [2]int64{total, free / (64 << 20)} // same disk ≈ same size and free space
		if seen[key] {
			continue
		}
		seen[key] = true
		r.Disks = append(r.Disks, DiskUse{Label: d.label, Path: d.path, Total: total, Free: free, UsedPct: float64(total-free) / float64(total) * 100})
	}
	if f, err := os.Open("/proc/meminfo"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			k, v, ok := strings.Cut(sc.Text(), ":")
			if !ok {
				continue
			}
			n, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			switch k {
			case "MemTotal":
				r.MemTotal = n * 1024
			case "MemAvailable":
				r.MemAvailable = n * 1024
			}
		}
		f.Close()
		if r.MemTotal > 0 {
			r.MemUsedPct = float64(r.MemTotal-r.MemAvailable) / float64(r.MemTotal) * 100
		}
	}
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		r.CPUBusy, r.CPUTotal = parseProcStat(string(b))
	}
	if m := e.NetMode(); m == NetModeNative || m == NetModeHost {
		if b, err := os.ReadFile("/proc/net/dev"); err == nil {
			r.NetRx, r.NetTx = parseNetDev(string(b))
		}
	}
	if len(r.Disks) == 0 && r.MemTotal == 0 {
		return nil
	}
	return r
}

// parseProcStat reads the "cpu" line: jiffies spent busy and in total.
func parseProcStat(s string) (busy, total uint64) {
	line, _, _ := strings.Cut(s, "\n")
	f := strings.Fields(line)
	if len(f) < 6 || f[0] != "cpu" {
		return 0, 0
	}
	// user nice system idle iowait irq softirq steal; guest time is already in user
	for i, v := range f[1:min(len(f), 9)] {
		n, _ := strconv.ParseUint(v, 10, 64)
		total += n
		if i != 3 && i != 4 {
			busy += n
		}
	}
	return busy, total
}

// parseNetDev sums the traffic of real interfaces: bridges, veth pairs and tunnels
// would count the same bytes again.
func parseNetDev(s string) (rx, tx uint64) {
	for _, line := range strings.Split(s, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		f := strings.Fields(rest)
		if !ok || len(f) < 9 {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" || slices.ContainsFunc([]string{"veth", "docker", "br-", "virbr", "tun", "wg", "tailscale", "podman", "cni"},
			func(p string) bool { return strings.HasPrefix(name, p) }) {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx, tx = rx+r, tx+t
	}
	return rx, tx
}

// DiskFreePct is the free share of the system disk, -1 when unknown (Problems).
func (r *HostResources) DiskFreePct() float64 {
	if r == nil || len(r.Disks) == 0 {
		return -1
	}
	return 100 - r.Disks[0].UsedPct
}
