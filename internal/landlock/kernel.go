// kernel.go judges the kernel's answers on its Landlock support and on its terminal input setting.
// It also names the confinement probe's prctl option, which every platform builds.

package landlock

import (
	"errors"
	"fmt"
	"syscall"
)

// minimumLandlockABI is the lowest Landlock ABI tenter restricts a process on.
const minimumLandlockABI = 9

// kernelWayForward is the way past a kernel that cannot run the restriction.
const kernelWayForward = "way forward: boot a kernel of Linux 7.1 or later"

// legacyTIOCSTIOff is the content of the `dev.tty.legacy_tiocsti` setting that stops a process typing into a terminal.
const legacyTIOCSTIOff = "0"

// ProbeOption is the prctl option number of the confinement probe's call: the bytes `TENT`, which no kernel defines.
// The restriction's seccomp filter kills a process that makes the call; without the filter the kernel answers EINVAL.
const ProbeOption = 0x54454e54

// CheckLegacyTIOCSTI judges value, the trimmed content of the kernel's `dev.tty.legacy_tiocsti` setting.
// It refuses anything but 0, since a restricted program shares its caller's controlling terminal.
// The refusal names the way forward: set the setting to 0 as root.
func CheckLegacyTIOCSTI(value string) error {
	if value == legacyTIOCSTIOff {
		return nil
	}
	return fmt.Errorf("tenter: dev.tty.legacy_tiocsti reads %q, so a restricted process could type into the caller's terminal; way forward: set `dev.tty.legacy_tiocsti` to `%s` as root",
		value, legacyTIOCSTIOff)
}

// CheckKernel judges the answer of LandlockABI: the ABI the kernel reports, or the error it returned.
// It refuses a kernel with Landlock disabled or absent, and one whose ABI is below 9.
// Each refusal names the way forward: boot a kernel of Linux 7.1 or later.
func CheckKernel(abi int, err error) error {
	if errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
		return fmt.Errorf("tenter: Landlock is disabled or absent on this kernel: %w; %s", err, kernelWayForward)
	}
	if err != nil {
		return fmt.Errorf("tenter: ask the kernel for its Landlock ABI: %w", err)
	}
	if abi < minimumLandlockABI {
		return fmt.Errorf("tenter: this kernel reports Landlock ABI %d, and tenter needs ABI %d; %s", abi, minimumLandlockABI, kernelWayForward)
	}
	return nil
}
