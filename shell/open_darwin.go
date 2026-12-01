package shell

import (
	"errors"
	"os/exec"
	"strings"
)

func hostOpen(target string) error {
	out, err := exec.Command("open", "--", target).CombinedOutput()
	if err != nil && len(out) > 0 {
		return errors.New(strings.TrimSpace(string(out)))
	}
	return err
}
