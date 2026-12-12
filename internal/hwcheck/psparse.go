package hwcheck

// Parsing of the Windows PowerShell hardware report. It has no build tag so
// it can be unit-tested on any OS.

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// list accepts either a JSON array or a single object (PowerShell unrolls
// one-element arrays in some versions).
type list[T any] []T

func (l *list[T]) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		return nil
	}
	if strings.HasPrefix(s, "[") {
		var v []T
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*l = v
		return nil
	}
	var one T
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	*l = []T{one}
	return nil
}

// num accepts a number, a numeric string, or a byte array (the registry's
// old MemorySize value is sometimes REG_BINARY).
type num int64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "null" || s == "" {
		return nil
	}
	if strings.HasPrefix(s, "[") {
		var bs []uint8
		if err := json.Unmarshal(b, &bs); err != nil {
			return nil
		}
		var v int64
		for i := len(bs) - 1; i >= 0; i-- {
			v = v<<8 | int64(bs[i])
		}
		*n = num(v)
		return nil
	}
	var f float64
	if _, err := fmt.Sscan(s, &f); err != nil {
		return nil
	}
	*n = num(f)
	return nil
}

type psOut struct {
	Hostname, Manufacturer, Model string
	PCSystemType                  int
	TotalPhysicalMemory           num
	HypervisorPresent             bool
	OSCaption, OSVersion          string
	CPU                           list[struct {
		Name                          string
		NumberOfCores                 int
		NumberOfLogicalProcessors     int
		VirtualizationFirmwareEnabled *bool
	}]
	Video list[struct {
		Name, DriverVersion, PNPDeviceID string
		AdapterRAM                       num
	}]
	Registry list[struct {
		DriverDesc   string
		QwMemorySize num
		MemorySize   num
	}]
	PhysicalDisks list[struct {
		FriendlyName, MediaType, BusType string
		Size                             num
	}]
	Volumes list[struct {
		DriveLetter         string
		SizeRemaining, Size num
	}]
	Adapters list[struct {
		InterfaceDescription, PhysicalMediaType, LinkSpeed string
		NdisPhysicalMedium                                 int
	}]
	BatteryCount int
	TPM          string
}

func fromPS(p *psOut) *Report {
	r := &Report{
		OS:               strings.TrimSpace(p.OSCaption + " " + p.OSVersion),
		Hostname:         p.Hostname,
		Manufacturer:     p.Manufacturer,
		Model:            p.Model,
		IsLaptop:         p.PCSystemType == 2, // 2 = Mobile
		RAMGB:            float64(p.TotalPhysicalMemory) / (1 << 30),
		HypervisorActive: p.HypervisorPresent,
		HasBattery:       p.BatteryCount > 0,
		TPM:              p.TPM,
	}
	if r.Hostname == "" {
		r.Hostname, _ = os.Hostname()
	}
	if r.TPM == "" {
		r.TPM = "unknown"
	}
	if len(p.CPU) > 0 {
		r.CPU = strings.TrimSpace(p.CPU[0].Name)
		for _, c := range p.CPU {
			r.CPUCores += c.NumberOfCores
			r.CPUThreads += c.NumberOfLogicalProcessors
		}
		r.VirtualizationOn = p.CPU[0].VirtualizationFirmwareEnabled
	}
	for _, v := range p.Video {
		g := GPU{Name: strings.TrimSpace(v.Name), Vendor: vendorOf(v.Name), VRAMMB: int64(v.AdapterRAM) / (1 << 20), VRAMSource: "wmi", DriverVersion: v.DriverVersion}
		// The registry has the true size for cards over 4 GB (AMD included).
		for _, rg := range p.Registry {
			if strings.EqualFold(strings.TrimSpace(rg.DriverDesc), g.Name) {
				size := int64(rg.QwMemorySize)
				if size == 0 {
					size = int64(rg.MemorySize)
				}
				if size > 0 {
					g.VRAMMB, g.VRAMSource = size/(1<<20), "registry"
				}
				break
			}
		}
		if strings.Contains(strings.ToLower(g.Name), "basic display") || strings.Contains(strings.ToLower(g.Name), "remote") {
			continue
		}
		r.GPUs = append(r.GPUs, g)
	}
	for _, d := range p.PhysicalDisks {
		r.Disks = append(r.Disks, Disk{Name: d.FriendlyName, MediaType: d.MediaType, BusType: d.BusType, SizeGB: int64(d.Size) / 1e9})
	}
	for _, v := range p.Volumes {
		r.Volumes = append(r.Volumes, Volume{Drive: v.DriveLetter + ":", FreeGB: int64(v.SizeRemaining) / 1e9, SizeGB: int64(v.Size) / 1e9})
	}
	for _, a := range p.Adapters {
		kind := "other"
		pm := strings.ToLower(a.PhysicalMediaType)
		switch {
		case strings.Contains(pm, "802.3") || a.NdisPhysicalMedium == 14:
			kind = "wired"
		case strings.Contains(pm, "wireless") || strings.Contains(pm, "native 802.11") || a.NdisPhysicalMedium == 9:
			kind = "wifi"
		}
		r.Adapters = append(r.Adapters, NetAdapter{Name: a.InterfaceDescription, Kind: kind, LinkSpeed: a.LinkSpeed})
	}
	return r
}

// parsePS reads the JSON printed by psScript.
func parsePS(out []byte) (*Report, error) {
	out = []byte(strings.TrimPrefix(strings.TrimSpace(string(out)), "\ufeff"))
	var p psOut
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, fmt.Errorf("could not read hardware check output: %w", err)
	}
	return fromPS(&p), nil
}
