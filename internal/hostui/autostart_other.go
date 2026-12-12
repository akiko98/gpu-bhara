//go:build !windows

package hostui

import "errors"

func autostartEnabled() (bool, bool) { return false, false }

func setAutostart(on bool) error {
	return errors.New("start with the computer is only supported on Windows")
}
