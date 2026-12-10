//go:build !windows

package main

import (
	"os"
	"syscall"
)

// canSelfRestart reports whether restartSelf is usable on this platform.
func canSelfRestart() bool { return true }

// restartSelf replaces the process image with a fresh copy of the binary.
// main's shutdown path has already stopped services and closed listeners, so
// the new instance can bind immediately; the PID is preserved, which keeps
// systemd / docker supervision attached to the same main process.
func restartSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(exe, os.Args, os.Environ())
}
