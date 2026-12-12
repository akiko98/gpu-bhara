//go:build !windows

package hwcheck

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// collect on Linux exists so the app can be developed and tested without a
// Windows PC. Hosts run Windows.
func collect(ctx context.Context) (*Report, error) {
	r := &Report{TPM: "unknown"}
	r.Hostname, _ = os.Hostname()
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				r.OS = strings.Trim(v, `"`)
			}
		}
	}
	if f, err := os.Open("/proc/meminfo"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "MemTotal:"); ok {
				kb, _ := strconv.ParseFloat(strings.Fields(v)[0], 64)
				r.RAMGB = kb / (1 << 20)
			}
		}
		f.Close()
	}
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		virt := false
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "model name"); ok && r.CPU == "" {
				r.CPU = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), ":"))
			}
			if strings.HasPrefix(l, "processor") {
				r.CPUThreads++
			}
			if strings.HasPrefix(l, "flags") && (strings.Contains(l, " vmx") || strings.Contains(l, " svm")) {
				virt = true
			}
			if strings.HasPrefix(l, "flags") && strings.Contains(l, " hypervisor") {
				r.HypervisorActive = true
			}
		}
		r.VirtualizationOn = &virt
		r.CPUCores = r.CPUThreads
	}
	if _, err := os.Stat("/dev/tpm0"); err == nil {
		r.TPM = "present"
	}
	if m, _ := filepath.Glob("/sys/class/power_supply/BAT*"); len(m) > 0 {
		r.HasBattery, r.IsLaptop = true, true
	}
	// Disks: rotational flag tells HDD from SSD.
	if ents, err := os.ReadDir("/sys/block"); err == nil {
		for _, e := range ents {
			n := e.Name()
			if strings.HasPrefix(n, "loop") || strings.HasPrefix(n, "ram") || strings.HasPrefix(n, "zram") {
				continue
			}
			rot, _ := os.ReadFile(filepath.Join("/sys/block", n, "queue/rotational"))
			sz, _ := os.ReadFile(filepath.Join("/sys/block", n, "size"))
			sectors, _ := strconv.ParseInt(strings.TrimSpace(string(sz)), 10, 64)
			if sectors == 0 {
				continue
			}
			mt := "SSD"
			if strings.TrimSpace(string(rot)) == "1" {
				mt = "HDD"
			}
			r.Disks = append(r.Disks, Disk{Name: n, MediaType: mt, SizeGB: sectors * 512 / 1e9})
		}
	}
	var st syscall.Statfs_t
	home, _ := os.UserHomeDir()
	if syscall.Statfs(home, &st) == nil {
		r.Volumes = append(r.Volumes, Volume{Drive: home, FreeGB: int64(st.Bavail) * int64(st.Bsize) / 1e9, SizeGB: int64(st.Blocks) * int64(st.Bsize) / 1e9})
	}
	// GPUs from lspci when present (nvidia-smi is merged in afterwards).
	if out, err := exec.CommandContext(ctx, "lspci").Output(); err == nil {
		for _, l := range strings.Split(string(out), "\n") {
			if strings.Contains(l, "VGA") || strings.Contains(l, "3D controller") {
				parts := strings.SplitN(l, ": ", 2)
				if len(parts) == 2 {
					r.GPUs = append(r.GPUs, GPU{Name: parts[1], Vendor: vendorOf(parts[1]), VRAMSource: "lspci"})
				}
			}
		}
	}
	if ents, err := os.ReadDir("/sys/class/net"); err == nil {
		for _, e := range ents {
			n := e.Name()
			if n == "lo" {
				continue
			}
			kind := "wired"
			if _, err := os.Stat(filepath.Join("/sys/class/net", n, "wireless")); err == nil {
				kind = "wifi"
			}
			r.Adapters = append(r.Adapters, NetAdapter{Name: n, Kind: kind})
		}
	}
	return r, nil
}
