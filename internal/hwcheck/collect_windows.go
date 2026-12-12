//go:build windows

package hwcheck

import (
	"context"
	"fmt"
	"time"

	"github.com/akiko98/gpu-bhara/internal/procutil"
)

// psScript reads everything in one PowerShell run (Windows PowerShell 5.1,
// built into Windows 10 and 11). It needs no admin rights; anything that
// fails comes back empty and is reported as "unknown".
const psScript = `
$ErrorActionPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
function Arr($x) { if ($null -eq $x) { return @() } ; return @($x) }
$cs  = Get-CimInstance Win32_ComputerSystem
$os  = Get-CimInstance Win32_OperatingSystem
$cpu = Arr (Get-CimInstance Win32_Processor | Select-Object Name, NumberOfCores, NumberOfLogicalProcessors, VirtualizationFirmwareEnabled)
$vc  = Arr (Get-CimInstance Win32_VideoController | Select-Object Name, AdapterRAM, DriverVersion, PNPDeviceID)
$reg = Arr (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}\0*' |
        ForEach-Object { [pscustomobject]@{ DriverDesc = $_.DriverDesc; QwMemorySize = $_.'HardwareInformation.qwMemorySize'; MemorySize = $_.'HardwareInformation.MemorySize' } })
$pd  = Arr (Get-PhysicalDisk | Select-Object FriendlyName, @{n='MediaType';e={"$($_.MediaType)"}}, @{n='BusType';e={"$($_.BusType)"}}, Size)
$vol = Arr (Get-Volume | Where-Object { $_.DriveLetter -and $_.DriveType -eq 'Fixed' } | Select-Object @{n='DriveLetter';e={"$($_.DriveLetter)"}}, SizeRemaining, Size)
$na  = Arr (Get-NetAdapter -Physical | Where-Object { $_.Status -eq 'Up' } | Select-Object InterfaceDescription, @{n='PhysicalMediaType';e={"$($_.PhysicalMediaType)"}}, @{n='NdisPhysicalMedium';e={[int]$_.NdisPhysicalMedium}}, LinkSpeed)
$bat = Arr (Get-CimInstance Win32_Battery)
$tpm = 'unknown'
try { $t = Get-CimInstance -Namespace 'root\cimv2\Security\MicrosoftTpm' -ClassName Win32_Tpm -ErrorAction Stop; if ($t) { $tpm = 'present' } else { $tpm = 'absent' } } catch { }
[pscustomobject]@{
  Hostname = $env:COMPUTERNAME
  Manufacturer = $cs.Manufacturer; Model = $cs.Model; PCSystemType = [int]$cs.PCSystemType
  TotalPhysicalMemory = [int64]$cs.TotalPhysicalMemory; HypervisorPresent = [bool]$cs.HypervisorPresent
  OSCaption = $os.Caption; OSVersion = $os.Version
  CPU = $cpu; Video = $vc; Registry = $reg; PhysicalDisks = $pd; Volumes = $vol; Adapters = $na
  BatteryCount = $bat.Count; TPM = $tpm
} | ConvertTo-Json -Depth 4 -Compress
`

func collect(ctx context.Context) (*Report, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := procutil.PowerShell(ctx, psScript)
	if err != nil {
		return nil, fmt.Errorf("hardware check (PowerShell) failed: %w", err)
	}
	return parsePS(out)
}
