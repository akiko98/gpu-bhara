// Package hwcheck finds out what a host PC has (GPU, VRAM, RAM, disks, CPU
// virtualisation, network adapter) and rates it against the platform's
// minimums.
//
// The minimums and tiers below are DEFAULTS CHOSEN FOR THE FIRST TEST, taken
// from the draft architecture and product plan. They are guesses: change them
// in Requirements once real hosts have been measured.
package hwcheck

import (
	"context"
	"encoding/csv"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/akiko98/gpu-bhara/internal/procutil"
)

type GPU struct {
	Name          string `json:"name"`
	Vendor        string `json:"vendor"` // nvidia, amd, intel, other
	VRAMMB        int64  `json:"vram_mb"`
	VRAMSource    string `json:"vram_source"` // nvidia-smi, registry, wmi (wmi caps at 4 GB)
	DriverVersion string `json:"driver_version,omitempty"`
}

type Disk struct {
	Name      string `json:"name"`
	MediaType string `json:"media_type"` // SSD, HDD, Unspecified
	BusType   string `json:"bus_type,omitempty"`
	SizeGB    int64  `json:"size_gb"`
}

type Volume struct {
	Drive  string `json:"drive"`
	FreeGB int64  `json:"free_gb"`
	SizeGB int64  `json:"size_gb"`
}

type NetAdapter struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"` // wired, wifi, other
	LinkSpeed string `json:"link_speed,omitempty"`
}

// Report is what the app shows and sends to the control server.
type Report struct {
	CollectedAt      time.Time    `json:"collected_at"`
	OS               string       `json:"os"`
	Hostname         string       `json:"hostname"`
	Manufacturer     string       `json:"manufacturer,omitempty"`
	Model            string       `json:"model,omitempty"`
	IsLaptop         bool         `json:"is_laptop"`
	CPU              string       `json:"cpu"`
	CPUCores         int          `json:"cpu_cores"`
	CPUThreads       int          `json:"cpu_threads"`
	VirtualizationOn *bool        `json:"virtualization_on,omitempty"` // nil = unknown
	HypervisorActive bool         `json:"hypervisor_active"`
	RAMGB            float64      `json:"ram_gb"`
	GPUs             []GPU        `json:"gpus"`
	Disks            []Disk       `json:"disks"`
	Volumes          []Volume     `json:"volumes"`
	Adapters         []NetAdapter `json:"adapters"`
	HasBattery       bool         `json:"has_battery"`
	TPM              string       `json:"tpm"` // "present", "absent", "unknown"
	Warnings         []string     `json:"warnings,omitempty"`
	Network          *NetResult   `json:"network,omitempty"`
}

// NetResult is filled by the netcheck package; it lives here so the whole
// check travels as one report.
type NetResult struct {
	DownloadMbps  float64   `json:"download_mbps"`
	UploadMbps    float64   `json:"upload_mbps"`
	LatencyMs     float64   `json:"latency_ms"`        // to the speed-test server
	JitterMs      float64   `json:"jitter_ms"`         // spread of the latency samples
	ServerLatency float64   `json:"server_latency_ms"` // to the control server, 0 = not measured
	SpeedTestHost string    `json:"speed_test_host"`
	MeasuredAt    time.Time `json:"measured_at"`
	Error         string    `json:"error,omitempty"`
}

// Collect runs the platform-specific collector.
func Collect(ctx context.Context) (*Report, error) {
	r, err := collect(ctx)
	if err != nil {
		return nil, err
	}
	r.CollectedAt = time.Now()
	r.OS = runtime.GOOS + " " + r.OS
	mergeNvidiaSMI(ctx, r)
	return r, nil
}

func vendorOf(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "nvidia") || strings.Contains(n, "geforce") || strings.Contains(n, "rtx") || strings.Contains(n, "quadro"):
		return "nvidia"
	case strings.Contains(n, "amd") || strings.Contains(n, "radeon") || strings.Contains(n, "ati "):
		return "amd"
	case strings.Contains(n, "intel"):
		return "intel"
	}
	return "other"
}

// NvidiaSMI runs nvidia-smi and returns one row per GPU. The agent uses it for
// telemetry too.
func NvidiaSMI(ctx context.Context, fields string) ([][]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu="+fields, "--format=csv,noheader,nounits")
	procutil.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	rd := csv.NewReader(strings.NewReader(string(out)))
	rd.TrimLeadingSpace = true
	return rd.ReadAll()
}

// mergeNvidiaSMI replaces the WMI VRAM figure (capped at 4 GB) with the real
// one for NVIDIA cards.
func mergeNvidiaSMI(ctx context.Context, r *Report) {
	rows, err := NvidiaSMI(ctx, "name,memory.total,driver_version")
	if err != nil {
		return
	}
	for _, row := range rows {
		if len(row) < 3 {
			continue
		}
		mb, _ := strconv.ParseFloat(strings.TrimSpace(row[1]), 64)
		name := strings.TrimSpace(row[0])
		matched := false
		for i := range r.GPUs {
			g := &r.GPUs[i]
			if g.Vendor == "nvidia" && g.VRAMSource != "nvidia-smi" && (strings.Contains(g.Name, name) || strings.Contains(name, g.Name)) {
				g.VRAMMB, g.VRAMSource, g.DriverVersion = int64(mb), "nvidia-smi", strings.TrimSpace(row[2])
				matched = true
				break
			}
		}
		if !matched {
			r.GPUs = append(r.GPUs, GPU{Name: name, Vendor: "nvidia", VRAMMB: int64(mb), VRAMSource: "nvidia-smi", DriverVersion: strings.TrimSpace(row[2])})
		}
	}
}

// ---- Rating ----

type Status string

const (
	Pass    Status = "pass"
	Warn    Status = "warn"
	Fail    Status = "fail"
	Unknown Status = "unknown"
)

type Item struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Value  string `json:"value"`
	Status Status `json:"status"`
	Hint   string `json:"hint,omitempty"`
}

type Rating struct {
	Items    []Item  `json:"items"`
	Eligible bool    `json:"eligible"`
	Tier     string  `json:"tier"`      // performance, standard, render, none
	TierNote string  `json:"tier_note"` // what the tier means
	BestGPU  *GPU    `json:"best_gpu,omitempty"`
	Estimate float64 `json:"estimate_bdt_per_hour"` // host's share, guess
}

// Requirements: DEFAULTS (guesses, marked in the docs). Change them here.
var Requirements = struct {
	MinVRAMMB, StandardVRAMMB, PerformanceVRAMMB int64
	MinRAMGB, GoodRAMGB                          float64
	MinFreeSSDGB, GoodFreeSSDGB                  int64
	MinDownMbps, MinUpMbps, GoodUpMbps           float64
	MaxLatencyMs, GoodLatencyMs                  float64
	PlatformFee                                  float64
	// Renter price per hour in BDT for each tier (product plan guesses).
	PriceBDT map[string]float64
}{
	MinVRAMMB: 6 * 1024, StandardVRAMMB: 8 * 1024, PerformanceVRAMMB: 10 * 1024,
	MinRAMGB: 16, GoodRAMGB: 32,
	MinFreeSSDGB: 150, GoodFreeSSDGB: 500,
	MinDownMbps: 30, MinUpMbps: 20, GoodUpMbps: 50,
	MaxLatencyMs: 40, GoodLatencyMs: 30,
	PlatformFee: 0.20,
	PriceBDT: map[string]float64{
		"performance": 65, // gaming Performance, Tk 60-70
		"standard":    37, // gaming Standard, Tk 35-40
		"render":      20, // rendering / compute on small cards, Tk 15-45
	},
}

func gb(mb int64) string { return fmt.Sprintf("%.0f GB", float64(mb)/1024) }

// Rate turns a report into pass/warn/fail items, an eligibility verdict and a
// tier. Network items are only rated when a network result is present.
func Rate(r *Report) Rating {
	q := Requirements
	var rt Rating
	add := func(it Item) { rt.Items = append(rt.Items, it) }

	// GPU: pick the dedicated NVIDIA/AMD card with most VRAM.
	var best *GPU
	for i := range r.GPUs {
		g := &r.GPUs[i]
		if g.Vendor != "nvidia" && g.Vendor != "amd" {
			continue
		}
		if best == nil || g.VRAMMB > best.VRAMMB {
			best = g
		}
	}
	gpuOK := false
	if best == nil {
		add(Item{"gpu", "Graphics card", "No NVIDIA or AMD card found", Fail, "The platform needs an NVIDIA RTX 20/30 series or a recent AMD Radeon card."})
	} else {
		rt.BestGPU = best
		st, hint := Pass, ""
		if best.Vendor == "amd" {
			hint = "AMD cards are accepted for gaming and Blender rendering; AI jobs are NVIDIA-only for now."
		}
		lower := strings.ToLower(best.Name)
		if best.Vendor == "nvidia" && (strings.Contains(lower, "gtx") || strings.Contains(lower, "mx")) {
			st, hint = Warn, "Older GTX cards may not support the game streaming encoder well. RTX 20 series or newer is preferred."
		}
		add(Item{"gpu", "Graphics card", best.Name, st, hint})
		gpuOK = true

		vs := Pass
		vhint := ""
		switch {
		case best.VRAMMB == 0:
			vs, vhint = Unknown, "Could not read the card's memory. Update the graphics driver and check again."
		case best.VRAMMB < q.MinVRAMMB:
			vs, vhint = Fail, fmt.Sprintf("At least %s of video memory is needed.", gb(q.MinVRAMMB))
			gpuOK = false
		case best.VRAMMB < q.StandardVRAMMB:
			vs, vhint = Warn, "6 GB cards can take rendering jobs but not gaming sessions."
		}
		v := gb(best.VRAMMB)
		if best.VRAMSource == "wmi" {
			v += " (Windows reports at most 4 GB; real value may be higher)"
		}
		add(Item{"vram", "Video memory (VRAM)", v, vs, vhint})
	}

	// RAM
	rs, rh := Pass, ""
	if r.RAMGB < q.MinRAMGB-0.6 { // 16 GB sticks report ~15.8
		rs, rh = Fail, fmt.Sprintf("At least %.0f GB of RAM is needed, because the rented session takes half of it.", q.MinRAMGB)
	} else if r.RAMGB < q.GoodRAMGB-1 {
		rs, rh = Warn, "Works, but 32 GB lets the PC take bigger jobs."
	}
	add(Item{"ram", "Memory (RAM)", fmt.Sprintf("%.0f GB", r.RAMGB), rs, rh})

	// SSD free space
	var freeSSD int64
	hasSSD, allHDD := false, len(r.Disks) > 0
	for _, d := range r.Disks {
		if strings.EqualFold(d.MediaType, "SSD") || strings.EqualFold(d.BusType, "NVMe") {
			hasSSD = true
		}
		if !strings.EqualFold(d.MediaType, "HDD") {
			allHDD = false
		}
	}
	for _, v := range r.Volumes {
		if v.FreeGB > freeSSD {
			freeSSD = v.FreeGB
		}
	}
	ds, dh := Pass, ""
	switch {
	case allHDD:
		ds, dh = Fail, "An SSD is needed: games and job files load too slowly from a hard disk."
	case freeSSD < q.MinFreeSSDGB:
		ds, dh = Fail, fmt.Sprintf("Free at least %d GB on a drive (best: an SSD).", q.MinFreeSSDGB)
	case freeSSD < q.GoodFreeSSDGB:
		ds, dh = Warn, fmt.Sprintf("Enough to test. Hosting the full game list needs about %d GB free.", q.GoodFreeSSDGB)
	}
	diskVal := fmt.Sprintf("%d GB free (largest drive)", freeSSD)
	if hasSSD {
		diskVal += ", SSD present"
	} else if !allHDD {
		diskVal += ", disk type unknown"
		if ds == Pass {
			ds = Warn
			dh = "Could not tell whether the drive is an SSD."
		}
	}
	add(Item{"ssd", "Storage", diskVal, ds, dh})

	// CPU virtualisation (needed by rent mode, not by this test version)
	switch {
	case r.HypervisorActive || (r.VirtualizationOn != nil && *r.VirtualizationOn):
		add(Item{"virt", "CPU virtualisation", "On", Pass, ""})
	case r.VirtualizationOn == nil:
		add(Item{"virt", "CPU virtualisation", "Unknown", Unknown, "Rent mode will check this itself."})
	default:
		add(Item{"virt", "CPU virtualisation", "Off in BIOS", Warn, "Rent mode needs it. Restart, open the BIOS (usually Del or F2) and turn on Intel VT-x / AMD SVM. Not needed for this test version."})
	}

	// Network adapter
	wired := false
	for _, a := range r.Adapters {
		if a.Kind == "wired" {
			wired = true
		}
	}
	if wired {
		add(Item{"link", "Connection type", "Wired (Ethernet)", Pass, ""})
	} else if len(r.Adapters) > 0 {
		add(Item{"link", "Connection type", "Wi-Fi", Warn, "A cable to the router gives renters a much smoother game stream."})
	}

	if r.IsLaptop {
		add(Item{"laptop", "PC type", "Laptop", Warn, "Laptops can host, but keep it plugged in and well cooled. Desktops are preferred."})
	}

	// Network speed
	netOK := true
	if n := r.Network; n != nil {
		if n.Error != "" && (n.DownloadMbps == 0 || n.UploadMbps == 0) {
			add(Item{"net", "Internet speed", "Test failed", Unknown, n.Error})
		} else {
			s := Pass
			h := ""
			if n.DownloadMbps < q.MinDownMbps || n.UploadMbps < q.MinUpMbps {
				s, h, netOK = Fail, fmt.Sprintf("Needs at least %.0f Mbps download and %.0f Mbps upload.", q.MinDownMbps, q.MinUpMbps), false
			} else if n.UploadMbps < q.GoodUpMbps {
				s, h = Warn, fmt.Sprintf("Upload under %.0f Mbps limits stream quality to 720p.", q.GoodUpMbps)
			}
			add(Item{"net", "Internet speed", fmt.Sprintf("%.0f Mbps down / %.0f Mbps up", n.DownloadMbps, n.UploadMbps), s, h})

			ls, lh := Pass, ""
			if n.LatencyMs > q.MaxLatencyMs {
				ls, lh = Warn, "High latency: this PC may only get rendering jobs, not gaming."
			} else if n.LatencyMs > q.GoodLatencyMs {
				ls, lh = Warn, "A bit high for fast games."
			}
			val := fmt.Sprintf("%.0f ms (jitter %.0f ms) to %s", n.LatencyMs, n.JitterMs, n.SpeedTestHost)
			if n.SpeedTestHost == "control server" && lh == "" {
				lh = "Measured to the GPU Bhara test server, which may be outside Bangladesh, so real in-country numbers may be better."
			}
			if n.ServerLatency > 0 && n.SpeedTestHost != "control server" {
				val += fmt.Sprintf("; %.0f ms to the control server", n.ServerLatency)
			}
			add(Item{"latency", "Latency", val, ls, lh})
		}
	} else {
		add(Item{"net", "Internet speed", "Not tested yet", Unknown, "Press Test internet."})
	}

	ramOK := rs != Fail
	diskOK := ds != Fail
	rt.Eligible = gpuOK && ramOK && diskOK && netOK

	switch {
	case !rt.Eligible:
		rt.Tier, rt.TierNote = "none", "This PC does not meet the minimum yet. Fix the red items and check again."
	case best.VRAMMB >= q.PerformanceVRAMMB:
		rt.Tier, rt.TierNote = "performance", "Gaming at 1440p/high settings, rendering and (NVIDIA) AI jobs."
	case best.VRAMMB >= q.StandardVRAMMB:
		rt.Tier, rt.TierNote = "standard", "Gaming at 1080p, rendering and (NVIDIA) AI jobs."
	default:
		rt.Tier, rt.TierNote = "render", "Rendering and small jobs; no gaming sessions."
	}
	if p, ok := q.PriceBDT[rt.Tier]; ok {
		rt.Estimate = p * (1 - q.PlatformFee)
	}
	return rt
}
