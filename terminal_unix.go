//go:build !windows

package loopshell

import "os"

func enableTerminalOutput(out *os.File) (func(), error) { return func() {}, nil }
