//go:build !windows

package shell

import (
	"os"
	"os/exec"
	"syscall"
)

func detachWorker(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func restrictWorkerEndpoint(*os.File) error { return nil } // Created with mode 0600.
