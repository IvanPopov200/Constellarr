//go:build !linux

package migration

import (
	"os"
	"syscall"
)

// sameMount falls back to device numbers where mount IDs are not available.
func sameMount(a, b string) (same, known bool) {
	first, errA := os.Stat(a)
	second, errB := os.Stat(b)
	if errA != nil || errB != nil {
		return false, false
	}
	x, okA := first.Sys().(*syscall.Stat_t)
	y, okB := second.Sys().(*syscall.Stat_t)
	return okA && okB && x.Dev == y.Dev, okA && okB
}
