//go:build !windows

// Package procutil hides the per-OS details of starting helper processes.
package procutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

func HideWindow(cmd *exec.Cmd) {}

func Detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// SingleInstance uses an advisory lock file on Linux/macOS (development only).
func SingleInstance(name string) (bool, error) {
	f, err := os.OpenFile(filepath.Join(os.TempDir(), name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return false, nil
	}
	_ = f.Truncate(0)
	_, _ = f.WriteString(strconv.Itoa(os.Getpid()))
	return true, nil // f stays open, and so locked, until exit
}

func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}
