//go:build !windows

package shell

import "github.com/adrianliechti/mola/internal/hostfs"

// hostDrives returns nothing: only Windows has drive letters to mount.
func hostDrives() []hostfs.Mount { return nil }
