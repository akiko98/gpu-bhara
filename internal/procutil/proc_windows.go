//go:build windows

// Package procutil hides the per-OS details of starting helper processes.
package procutil

import (
	"os/exec"
	"syscall"
	"unsafe"
)

const createNoWindow = 0x08000000

// HideWindow stops a console window flashing up for helper commands.
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// Detach starts a background process with no console that outlives the app.
func Detach(cmd *exec.Cmd) {
	const detachedProcess = 0x00000008
	const newProcessGroup = 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow | newProcessGroup | detachedProcess}
}

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
	procOpenProcess  = kernel32.NewProc("OpenProcess")
	procGetExitCode  = kernel32.NewProc("GetExitCodeProcess")
)

const errorAlreadyExists = 183

// SingleInstance holds a named mutex for the life of the process. It returns
// false when another copy already holds it.
func SingleInstance(name string) (bool, error) {
	p, err := syscall.UTF16PtrFromString("Local\\" + name)
	if err != nil {
		return false, err
	}
	h, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return false, callErr
	}
	if errno, ok := callErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		return false, nil
	}
	return true, nil // handle is kept open on purpose until the process exits
}

// Alive reports whether a process with this PID is still running.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	const processQueryLimitedInformation = 0x1000
	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return false
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	var code uint32
	r, _, _ := procGetExitCode.Call(h, uintptr(unsafe.Pointer(&code)))
	const stillActive = 259
	return r != 0 && code == stillActive
}
