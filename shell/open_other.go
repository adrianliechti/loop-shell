//go:build !darwin && !windows

package shell

import (
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// hostOpen does not capture xdg-open's output: a browser it starts could
// keep that pipe open for as long as it runs. A launch that is still running
// after a few seconds counts as opened.
func hostOpen(target string) error {
	cmd := exec.Command("xdg-open", target)
	if errors.Is(cmd.Err, exec.ErrNotFound) {
		return errors.New("the host has no xdg-open")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("xdg-open on the host failed: %w", err)
		}
		return nil
	case <-time.After(5 * time.Second):
		return nil
	}
}
