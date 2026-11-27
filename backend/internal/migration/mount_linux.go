//go:build linux

package migration

import "golang.org/x/sys/unix"

// sameMount compares mount IDs: link(2) fails across bind mounts even when they share a filesystem.
func sameMount(a, b string) (same, known bool) {
	var first, second unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, a, 0, unix.STATX_MNT_ID, &first) != nil || unix.Statx(unix.AT_FDCWD, b, 0, unix.STATX_MNT_ID, &second) != nil {
		return false, false
	}
	if first.Mask&second.Mask&unix.STATX_MNT_ID == 0 {
		return first.Dev_major == second.Dev_major && first.Dev_minor == second.Dev_minor, true
	}
	return first.Mnt_id == second.Mnt_id, true
}
