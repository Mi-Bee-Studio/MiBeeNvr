//go:build !windows

package api

import "syscall"

// diskFree reports the free and total bytes of the filesystem holding path.
// Zero values mean "unknown" and degrade the recommendation to fleet size.
func diskFree(path string) (free, total int64) {
	if path == "" {
		return 0, 0
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize)
}
