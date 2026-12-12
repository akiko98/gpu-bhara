package procutil

import (
	"context"
	"encoding/base64"
	"os/exec"
	"unicode/utf16"
)

// PowerShell runs a script with Windows PowerShell, passed as -EncodedCommand
// (base64 of UTF-16LE) so quotes in the script survive the command line.
func PowerShell(ctx context.Context, script string) ([]byte, error) {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 0, len(u)*2)
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	HideWindow(cmd)
	return cmd.Output()
}
