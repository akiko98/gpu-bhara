// Package rentmode is a STUB.
//
// The design (architecture doc, "Host app and network security in depth"):
// when the host presses Start renting, the PC restarts into a signed,
// read-only Linux image on a second partition or USB SSD (A/B copies). That
// image runs the agent, QEMU/KVM with the GPU passed through, the firewall
// and the WireGuard tunnel; the host's Windows drive is never mounted.
//
// None of that exists yet. In this first version "Start renting" only marks
// the PC as available on the control server while Windows keeps running, so
// the whole sign-up, check and heartbeat path can be tested with a real host.
// No renter can connect.
package rentmode

import "errors"

// ErrNotBuilt is returned by every call until rent mode is built.
var ErrNotBuilt = errors.New("rent mode is not built yet (stub): the PC stays in Windows and no renter can connect")

// Installed reports whether the rent-mode image is on this PC.
func Installed() bool { return false }

// Install would shrink a partition (or use a USB SSD), write the signed image
// and add a boot entry. STUB.
func Install() error { return ErrNotBuilt }

// Enter would set the next boot to rent mode and restart the PC. STUB: it
// does nothing and returns ErrNotBuilt; callers carry on in test mode.
func Enter() error { return ErrNotBuilt }

// Exit would restart from rent mode back into Windows. STUB.
func Exit() error { return ErrNotBuilt }

// Note is shown to the host in the app.
const Note = "Test mode: rent mode (restart into the locked platform system) is not built yet, so your PC stays in Windows and nobody can connect to it."
