package shell

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/adrianliechti/mola/internal/hostfs"
	"github.com/adrianliechti/roomette"
	"github.com/gofrs/flock"
	"golang.org/x/term"
)

//go:embed guest-init.sh
var initScript []byte

//go:embed launch.sh
var launchScript []byte

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func sessionConfig(dir string, mounts []hostfs.Mount, command []string, terminal *os.File) []byte {
	var s strings.Builder
	fmt.Fprintln(&s, "gateway="+quote(roomette.GatewayIP), "workdir="+quote(dir))
	// The guest mounts the home itself. List each drive by its 9P port.
	s.WriteString("drives=(")
	for i, m := range mounts {
		if i > 0 {
			fmt.Fprintf(&s, " [%d]=%s", sharePort(i), quote(m.Guest))
		}
	}
	s.WriteString(" )\n")
	termName := os.Getenv("TERM")
	if terminal != nil {
		if termName == "" {
			termName = "xterm-256color"
		}
		w, h := terminalSize(terminal)
		fmt.Fprintf(&s, "terminal=yes cols=%d rows=%d\n", w, h)
	} else {
		fmt.Fprintln(&s, "terminal=no")
	}
	fmt.Fprintln(&s, "export TERM="+quote(termName))
	s.WriteString("command=(")
	for _, arg := range command {
		s.WriteByte(' ')
		s.WriteString(quote(arg))
	}
	s.WriteString(" )\n")
	return []byte(s.String())
}

func runGuest(parent context.Context, mounts []hostfs.Mount, cfg Config, command []string, terminal *os.File) (int, error) {
	state, err := stateDir(cfg.StateDir)
	if err != nil {
		return 1, err
	}
	lock := flock.New(filepath.Join(state, "session.lock"))
	ok, err := lock.TryLock()
	if err != nil {
		return 1, err
	}
	if !ok {
		return 1, fmt.Errorf("another shell is using %s", state)
	}
	defer lock.Unlock()
	image, err := openDebianDisk()
	if err != nil {
		return 1, fmt.Errorf("open Debian image: %w", err)
	}
	if image.File != nil {
		defer image.File.Close()
	}
	kpath := os.Getenv("ROOMETTE_KERNEL")
	if dir := os.Getenv("ROOMETTE_DIR"); kpath == "" && dir != "" {
		kpath = filepath.Join(dir, "bundle", "roomette.wasm")
	}
	kernel, err := loadKernel(kpath)
	if err != nil {
		return 1, err
	}
	data, err := dataDisk(state, kernel)
	if err != nil {
		return 1, err
	}
	dataFile, err := os.OpenFile(data, os.O_RDWR, 0)
	if err != nil {
		return 1, err
	}
	defer dataFile.Close()
	dataStat, err := dataFile.Stat()
	if err != nil {
		return 1, err
	}
	status, err := os.CreateTemp(state, ".exit-*")
	if err != nil {
		return 1, err
	}
	defer os.Remove(status.Name())
	defer status.Close()
	disks := []roomette.Disk{
		image,
		// A guest flush does not wait for the drive to empty its cache, which
		// takes milliseconds on macOS. After a power failure the file system
		// is still consistent, but the newest writes may be missing.
		{File: dataFile, Size: dataStat.Size(), Sync: roomette.SyncOrdered},
		{File: status, Size: 4096},
	}
	if terminal != nil {
		fd := int(cfg.Stdin.(*os.File).Fd())
		old, err := term.MakeRaw(fd)
		if err != nil {
			return 1, err
		}
		defer term.Restore(fd, old)
		restore, err := enableTerminalOutput(terminal)
		if err != nil {
			return 1, err
		}
		defer restore()
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	network, err := roomette.NewNetwork(ctx)
	if err != nil {
		return 1, err
	}
	var s services
	defer func() {
		cancel(nil)
		network.Close()
		s.wg.Wait()
	}()
	if err := s.start(ctx, cancel, network, mounts, cfg, terminal); err != nil {
		return 1, err
	}
	var log bytes.Buffer
	files := map[string][]byte{
		"kw/layer/usr/local/sbin/": nil, "kw/layer/usr/local/sbin/kw-init": initScript,
		"mola-config": sessionConfig(cfg.Dir, mounts, command, terminal), "mola-launch": launchScript,
		"etc/inittab": []byte("::sysinit:/bin/sh /mola-rescue\n"),
		"mola-rescue": []byte("echo 'Could not mount Debian' >&2\n/bin/busybox cat /run/kw-base >&2\nexec /bin/busybox halt -f\n"),
	}
	err = roomette.Run(ctx, roomette.Config{
		Kernel:    kernel,
		Network:   network,
		Disks:     disks,
		InitFiles: files,
		Console:   &log,
	})
	if parent.Err() != nil {
		return 130, context.Cause(parent)
	}
	if cause := context.Cause(ctx); cause != nil {
		return 1, cause
	}
	if err != nil {
		return 1, fmt.Errorf("%w\n%s", err, strings.TrimSpace(log.String()))
	}
	var b [64]byte
	n, _ := status.ReadAt(b[:], 0)
	line, _, _ := strings.Cut(string(b[:n]), "\n")
	number, ok := strings.CutPrefix(line, "mola ")
	code, err := strconv.Atoi(number)
	if !ok || err != nil || code < 0 || code > 255 {
		return 1, errors.New("Debian stopped before reporting a session exit status\n" + strings.TrimSpace(log.String()))
	}
	if err := s.drain(ctx); err != nil {
		return 1, err
	}
	return code, nil
}
