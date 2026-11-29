//go:build !windows

package shell

import "os"

func enableTerminalOutput(out *os.File) (func(), error) { return func() {}, nil }
