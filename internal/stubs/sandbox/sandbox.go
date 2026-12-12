// Package sandbox is a STUB.
//
// The design: every renter session runs in a hardware-isolated VM (Kata
// micro-VM for compute, a full Windows QEMU/KVM VM for gaming) with the GPU
// passed through by VFIO, one renter per GPU, a throw-away encrypted disk,
// network egress only through the platform's Dhaka exit, and a GPU reset and
// VRAM check after each session. It only ever runs inside rent mode.
//
// Nothing here runs renter code. The agent never starts a session in this
// version; the control server never sends one.
package sandbox

import "errors"

var ErrNotBuilt = errors.New("VM sandbox is not built yet (stub)")

type SessionSpec struct {
	SessionID string
	Kind      string // "gaming", "render", "compute"
	Image     string
}

// Start would boot a VM for a renter session. STUB.
func Start(SessionSpec) error { return ErrNotBuilt }

// Destroy would tear the VM down, throw away its disk key and reset the GPU. STUB.
func Destroy(sessionID string) error { return ErrNotBuilt }
