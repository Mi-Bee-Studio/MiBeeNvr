//go:build windows

package api

// diskFree is unavailable without a platform-specific call on Windows; the
// recommendation falls back to fleet size.
func diskFree(string) (free, total int64) { return 0, 0 }
