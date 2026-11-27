package downloads

import "testing"

// FakeFreeSpace makes every free-space check see free() until the test ends; call it before New.
func FakeFreeSpace(t *testing.T, free func() int64) {
	real := diskSpace
	diskSpace = func(string) (int64, int64, error) { return free(), 2 << 40, nil }
	t.Cleanup(func() { diskSpace = real })
}
