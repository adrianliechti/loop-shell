// Package shell runs commands in an embedded Debian system with a live host home.
package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/adrianliechti/mola/internal/hostfs"
	"golang.org/x/term"
)

// Config controls one Debian session.
type Config struct {
	// HomeDir is the host directory mounted read-write at /home/user.
	// The default is the host user's home.
	HomeDir string
	// DisableDrives skips the local Windows drives that are otherwise
	// mounted read-write at /mnt/c, /mnt/d, and so on. Other hosts have no
	// drives to mount.
	DisableDrives bool
	// Dir is the absolute Linux working directory. By default Run maps the
	// host working directory into the home or a drive, falling back to
	// /home/user.
	Dir string
	// StateDir holds the writable Debian disk and session lock. The default
	// is MOLA_HOME or, when unset, .mola under the host user's home.
	StateDir string

	// Stdin, Stdout, and Stderr carry guest I/O. A nil input supplies EOF,
	// and nil outputs discard their stream. Pass terminal files for stdin
	// and stdout to enable interactive Bash, job control, and resizing.
	// Run interrupts reads from *os.File on exit. Other blocking readers
	// and writers must be unblocked by their owner.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Run starts command with its arguments in Debian, or Bash when no command
// is given. It returns the guest's exit code with a nil error even for nonzero
// exits. Startup, I/O, and context cancellation failures return an error.
func Run(ctx context.Context, cfg Config, command ...string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 130, err
	}
	if cfg.Dir != "" && !path.IsAbs(cfg.Dir) {
		return 1, errors.New("guest working directory must be an absolute Linux path")
	}
	var err error
	if cfg.HomeDir == "" {
		cfg.HomeDir, err = os.UserHomeDir()
		if err != nil {
			return 1, err
		}
	}
	home, err := filepath.Abs(cfg.HomeDir)
	if err != nil {
		return 1, err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return 1, err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return 1, fmt.Errorf("open shared home: %w", err)
	}
	defer root.Close()
	mounts := []hostfs.Mount{{Guest: hostfs.Mountpoint, Root: root}}
	if !cfg.DisableDrives {
		for _, m := range hostDrives() {
			defer m.Root.Close()
			mounts = append(mounts, m)
		}
	}
	if cfg.Dir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return 1, err
		}
		cwd, err = filepath.EvalSymlinks(cwd)
		if err != nil {
			return 1, err
		}
		cfg.Dir = mappedDir(mounts, cwd)
	}
	input, _ := cfg.Stdin.(*os.File)
	output, _ := cfg.Stdout.(*os.File)
	if input == nil || output == nil || !term.IsTerminal(int(input.Fd())) || !term.IsTerminal(int(output.Fd())) {
		output = nil
	}
	if cfg.Stdin == nil {
		cfg.Stdin = strings.NewReader("")
	}
	if cfg.Stdout == nil {
		cfg.Stdout = io.Discard
	}
	if cfg.Stderr == nil {
		cfg.Stderr = io.Discard
	}
	if len(command) == 0 {
		command = []string{"/bin/bash"}
	}
	return runGuest(ctx, mounts, cfg, command, output)
}

// mappedDir prefers the home, listed first, over a drive that contains it.
func mappedDir(mounts []hostfs.Mount, cwd string) string {
	if dir, ok := hostfs.GuestPath(mounts, cwd); ok {
		return dir
	}
	return hostfs.Mountpoint
}
