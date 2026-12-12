package hwcheck

import "testing"

// A trimmed sample of what psScript prints on Windows 11 with an RTX 3060:
// note PowerShell unrolls one-element arrays into single objects, and the
// WMI AdapterRAM is capped at 4 GB.
const samplePS = "\ufeff" + `{"Hostname":"DESKTOP-ABC","Manufacturer":"Gigabyte Technology Co., Ltd.","Model":"B550M DS3H","PCSystemType":1,
"TotalPhysicalMemory":34276024320,"HypervisorPresent":false,"OSCaption":"Microsoft Windows 11 Home","OSVersion":"10.0.22631",
"CPU":{"Name":"AMD Ryzen 5 5600X 6-Core Processor","NumberOfCores":6,"NumberOfLogicalProcessors":12,"VirtualizationFirmwareEnabled":true},
"Video":{"Name":"NVIDIA GeForce RTX 3060","AdapterRAM":4293918720,"DriverVersion":"32.0.15.6636","PNPDeviceID":"PCI\\VEN_10DE"},
"Registry":[{"DriverDesc":"NVIDIA GeForce RTX 3060","QwMemorySize":12884901888,"MemorySize":null}],
"PhysicalDisks":[{"FriendlyName":"Samsung SSD 980 1TB","MediaType":"Unspecified","BusType":"NVMe","Size":1000204886016},
                 {"FriendlyName":"ST2000DM008","MediaType":"HDD","BusType":"SATA","Size":2000398934016}],
"Volumes":[{"DriveLetter":"C","SizeRemaining":312000000000,"Size":499000000000},{"DriveLetter":"D","SizeRemaining":640000000000,"Size":1500000000000}],
"Adapters":{"InterfaceDescription":"Realtek PCIe GbE Family Controller","PhysicalMediaType":"802.3","NdisPhysicalMedium":14,"LinkSpeed":"1 Gbps"},
"BatteryCount":0,"TPM":"unknown"}`

func TestParsePS(t *testing.T) {
	r, err := parsePS([]byte(samplePS))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.GPUs) != 1 || r.GPUs[0].VRAMMB != 12288 || r.GPUs[0].VRAMSource != "registry" || r.GPUs[0].Vendor != "nvidia" {
		t.Fatalf("gpu: %+v", r.GPUs)
	}
	if r.RAMGB < 31 || r.RAMGB > 33 {
		t.Fatalf("ram %v", r.RAMGB)
	}
	if r.CPUThreads != 12 || r.VirtualizationOn == nil || !*r.VirtualizationOn {
		t.Fatalf("cpu %+v", r)
	}
	if len(r.Disks) != 2 || len(r.Volumes) != 2 || len(r.Adapters) != 1 || r.Adapters[0].Kind != "wired" {
		t.Fatalf("disks/vols/adapters %+v %+v %+v", r.Disks, r.Volumes, r.Adapters)
	}
	r.Network = &NetResult{DownloadMbps: 95, UploadMbps: 90, LatencyMs: 6, SpeedTestHost: "speed.cloudflare.com"}
	rt := Rate(r)
	if !rt.Eligible || rt.Tier != "performance" {
		t.Fatalf("rating %+v", rt)
	}
	for _, it := range rt.Items {
		if it.Status != Pass && it.Key != "ram" {
			t.Errorf("unexpected %s: %s %s", it.Key, it.Status, it.Hint)
		}
	}
}

func TestNumBinary(t *testing.T) {
	var n num
	if err := n.UnmarshalJSON([]byte(`[0,0,0,128]`)); err != nil || int64(n) != 2147483648 {
		t.Fatalf("got %d %v", n, err)
	}
}

func base() *Report {
	return &Report{
		RAMGB:    16,
		GPUs:     []GPU{{Name: "AMD Radeon RX 6600", Vendor: "amd", VRAMMB: 8192}},
		Disks:    []Disk{{MediaType: "SSD"}},
		Volumes:  []Volume{{FreeGB: 300}},
		Adapters: []NetAdapter{{Kind: "wifi"}},
		Network:  &NetResult{DownloadMbps: 60, UploadMbps: 40, LatencyMs: 12},
	}
}

func TestRateTiers(t *testing.T) {
	r := base()
	if rt := Rate(r); !rt.Eligible || rt.Tier != "standard" || rt.Estimate <= 0 {
		t.Fatalf("8 GB AMD should be standard: %+v", rt)
	}
	r.GPUs[0].VRAMMB = 6144
	if rt := Rate(r); !rt.Eligible || rt.Tier != "render" {
		t.Fatalf("6 GB should be render: %+v", rt)
	}
	r.GPUs[0].VRAMMB = 4096
	if rt := Rate(r); rt.Eligible {
		t.Fatal("4 GB should not be eligible")
	}
	r = base()
	r.Disks = []Disk{{MediaType: "HDD"}}
	if rt := Rate(r); rt.Eligible {
		t.Fatal("HDD-only should not be eligible")
	}
	r = base()
	r.Network.UploadMbps = 5
	if rt := Rate(r); rt.Eligible {
		t.Fatal("5 Mbps upload should not be eligible")
	}
	r = base()
	r.GPUs = []GPU{{Name: "Intel UHD 630", Vendor: "intel"}}
	if rt := Rate(r); rt.Eligible {
		t.Fatal("integrated graphics should not be eligible")
	}
}
