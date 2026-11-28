//go:build !windows

package loopshell

import "os"

func sizeSparseDisk(f *os.File, size int64) error {
	return f.Truncate(size)
}
