//go:build windows

package main

import "errors"

// canSelfRestart reports whether restartSelf is usable on this platform. The
// Windows desktop build runs as a tray app; a supervised restart is not
// guaranteed there, so the API keeps answering restart_required.
func canSelfRestart() bool { return false }

// restartSelf is never reached when canSelfRestart is false.
func restartSelf() error { return errors.New("in-process restart is not supported on Windows") }
