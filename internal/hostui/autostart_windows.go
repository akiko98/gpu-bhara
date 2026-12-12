//go:build windows

package hostui

import (
	"os/exec"
	"strings"

	"github.com/akiko98/gpu-bhara/internal/procutil"
)

// The agent starts with Windows through the current user's Run key, which
// needs no admin rights. DEFAULT for this version; a Windows service comes
// with the signed installer.
const runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
const runValue = "GPUBharaAgent"

func autostartEnabled() (bool, bool) {
	cmd := exec.Command("reg", "query", runKey, "/v", runValue)
	procutil.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return false, true
	}
	return strings.Contains(strings.ToLower(string(out)), strings.ToLower(agentPath())), true
}

func setAutostart(on bool) error {
	var cmd *exec.Cmd
	if on {
		cmd = exec.Command("reg", "add", runKey, "/v", runValue, "/t", "REG_SZ", "/d", `"`+agentPath()+`"`, "/f")
	} else {
		cmd = exec.Command("reg", "delete", runKey, "/v", runValue, "/f")
	}
	procutil.HideWindow(cmd)
	return cmd.Run()
}
