//go:build linux

package migration

import "golang.org/x/sys/unix"

// sameMount compares mount IDs: link(2) fails across bind mounts even when they share a filesystem.
func sameMount(a, b string) (same, known bool) {
	var first, second unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, a, 0, unix.STATX_MNT_ID, &first) != nil || unix.Statx(unix.AT_FDCWD, b, 0, unix.STATX_MNT_ID, &second) != nil {
		return false, false
	}
	// Kernels before 5.8 omit mount IDs, and device numbers cannot tell bind mounts apart.
	if first.Mask&second.Mask&unix.STATX_MNT_ID == 0 {
		return false, false
	}
	return first.Mnt_id == second.Mnt_id, true
}
