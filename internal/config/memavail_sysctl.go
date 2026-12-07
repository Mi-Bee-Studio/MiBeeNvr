// SPDX-License-Identifier: MIT

//go:build darwin || freebsd

package config

import (
	"runtime"

	"golang.org/x/sys/unix"
)

// sysTotalMemMB reports TOTAL physical RAM in MB via sysctl — the best
// available signal on platforms without /proc/meminfo (see memAvailableMB).
// ok=false lets the caller fall back to the conservative floor.
func sysTotalMemMB() (int, bool) {
	// darwin: hw.memsize (bytes); freebsd: hw.physmem (bytes).
	name := "hw.memsize"
	if runtime.GOOS == "freebsd" {
		name = "hw.physmem"
	}
	b, err := unix.SysctlUint64(name)
	if err != nil || b == 0 {
		return 0, false
	}
	return int(b / (1024 * 1024)), true
}
