// SPDX-License-Identifier: MIT

//go:build !darwin && !freebsd

package config

// sysTotalMemMB has no sysctl-based total-RAM probe on this platform (Linux
// uses /proc/meminfo directly; windows/native builds keep the conservative
// floor). ok=false sends the caller to its fallback.
func sysTotalMemMB() (int, bool) {
	return 0, false
}
