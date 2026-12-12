//go:build !windows

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func readBattery(ctx context.Context) (*bool, *int) {
	m, _ := filepath.Glob("/sys/class/power_supply/BAT*")
	if len(m) == 0 {
		return nil, nil
	}
	st, _ := os.ReadFile(filepath.Join(m[0], "status"))
	on := strings.TrimSpace(string(st)) == "Discharging"
	if c, err := os.ReadFile(filepath.Join(m[0], "capacity")); err == nil {
		if p, err := strconv.Atoi(strings.TrimSpace(string(c))); err == nil {
			return &on, &p
		}
	}
	return &on, nil
}
