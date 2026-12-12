//go:build windows

package agent

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/akiko98/gpu-bhara/internal/procutil"
)

// readBattery uses Win32_Battery, which also covers many USB UPS units that
// report themselves to Windows as a battery. BatteryStatus 1 = discharging.
func readBattery(ctx context.Context) (*bool, *int) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := procutil.PowerShell(ctx,
		`$b = Get-CimInstance Win32_Battery | Select-Object -First 1; if ($b) { "$($b.BatteryStatus) $($b.EstimatedChargeRemaining)" }`)
	if err != nil {
		return nil, nil
	}
	f := strings.Fields(string(out))
	if len(f) < 1 {
		no := false // no battery or UPS seen: on mains, as far as we know
		return &no, nil
	}
	status, _ := strconv.Atoi(f[0])
	on := status == 1
	if len(f) > 1 {
		if p, err := strconv.Atoi(f[1]); err == nil {
			return &on, &p
		}
	}
	return &on, nil
}
