//go:build !linux

package migration

// sameMount reports unknown: device numbers cannot tell bind mounts apart, so a guess could promise hardlinks that fail.
func sameMount(a, b string) (same, known bool) {
	return false, false
}
