package api

import "sync"

// restartFunc triggers an in-process restart: main performs the same graceful
// shutdown as SIGTERM and then re-execs the binary, so a staged backup restore
// is applied at startup instead of waiting for a manual reboot. Injected from
// main via SetRestartFunc; nil means this platform/build cannot restart itself
// and callers must fall back to restart_required.
var (
	restartMu   sync.Mutex
	restartFunc func()
)

// SetRestartFunc wires the restart trigger. Called once from main.
func SetRestartFunc(f func()) {
	restartMu.Lock()
	restartFunc = f
	restartMu.Unlock()
}

// getRestartFunc returns the wired trigger (nil when unsupported).
func getRestartFunc() func() {
	restartMu.Lock()
	defer restartMu.Unlock()
	return restartFunc
}
