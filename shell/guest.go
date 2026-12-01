package shell

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/adrianliechti/mola/internal/hostfs"
	"github.com/adrianliechti/roomette"
)

//go:embed guest-init.sh
var initScript []byte

//go:embed guest-session.sh
var sessionScript []byte

//go:embed launch.sh
var launchScript []byte

//go:embed guest-ports.sh
var portsScript []byte

//go:embed guest-relay.pl
var relayScript []byte

const guestControlPort = 10000

type guestSettings struct {
	Home          string
	DisableDrives bool
	Distro        string
	Kernel        string
}

func guestSettingsFor(cfg Config) (guestSettings, error) {
	g := guestSettings{Home: cfg.HomeDir, DisableDrives: runtime.GOOS == "windows" && cfg.DisableDrives,
		Distro: os.Getenv("ROOMETTE_DISTRO"), Kernel: os.Getenv("ROOMETTE_KERNEL")}
	if dir := os.Getenv("ROOMETTE_DIR"); g.Kernel == "" && dir != "" {
		g.Kernel = filepath.Join(dir, "bundle", "roomette.wasm")
	}
	for _, p := range []*string{&g.Distro, &g.Kernel} {
		if *p != "" {
			abs, err := filepath.Abs(*p)
			if err != nil {
				return guestSettings{}, err
			}
			*p = abs
		}
	}
	return g, nil
}

func (g guestSettings) identity() [sha256.Size]byte {
	settings := fmt.Sprintf("%s\x00%t\x00%s\x00%s", g.Home, g.DisableDrives, g.Distro, g.Kernel)
	return sha256.Sum256([]byte(settings))
}

type guest struct {
	ctx     context.Context
	cancel  context.CancelCauseFunc
	ready   chan struct{}
	done    chan struct{}
	launch  chan uint16
	network *roomette.Network
	err     error
}

func startGuest(ctx context.Context, state string, settings guestSettings, mounts []hostfs.Mount) *guest {
	ctx, cancel := context.WithCancelCause(ctx)
	g := &guest{ctx: ctx, cancel: cancel, ready: make(chan struct{}),
		done: make(chan struct{}), launch: make(chan uint16)}
	go func() {
		g.err = g.run(state, settings, mounts)
		cause := g.err
		if cause == nil {
			cause = errors.New("Debian stopped before the session completed")
		}
		cancel(cause)
		close(g.done)
	}()
	return g
}

func (g *guest) shutdown() error {
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case g.launch <- 0:
		select {
		case <-g.done:
			return g.err
		case <-timer.C:
		}
	case <-g.done:
		return g.err
	case <-timer.C:
	}
	g.cancel(errors.New("timed out shutting down Debian"))
	<-g.done
	return context.Cause(g.ctx)
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func (g *guest) run(state string, settings guestSettings, mounts []hostfs.Mount) error {
	defer func() {
		for _, m := range mounts {
			m.Root.Close()
		}
	}()
	// Runs after the services stop and before the roots close.
	fsState := hostfs.NewState()
	defer fsState.Close()
	image, err := openDebianDisk(settings.Distro)
	if err != nil {
		return fmt.Errorf("open Debian image: %w", err)
	}
	if image.File != nil {
		defer image.File.Close()
	}
	kernel, err := roomette.KernelBytes(settings.Kernel)
	if err != nil {
		return err
	}
	data, err := dataDisk(state, kernel)
	if err != nil {
		return err
	}
	dataFile, err := os.OpenFile(data, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer dataFile.Close()
	stat, err := dataFile.Stat()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(g.ctx)
	network, err := roomette.NewNetwork(ctx)
	if err != nil {
		cancel(nil)
		return err
	}
	var s services
	defer func() {
		cancel(nil)
		network.Close()
		s.wg.Wait()
	}()
	var stopping atomic.Bool
	if err := s.startGuest(ctx, cancel, network, mounts, fsState, g.launch, &stopping); err != nil {
		return err
	}
	g.network = network
	close(g.ready)

	var config strings.Builder
	fmt.Fprintln(&config, "gateway="+quote(roomette.GatewayIP))
	fmt.Fprintf(&config, "guest_ip=%s ports_port=%d\n", quote(roomette.GuestIP), guestPortsPort)
	config.WriteString("drives=(")
	for i, m := range mounts[1:] {
		fmt.Fprintf(&config, " [%d]=%s", sharePort(i+1), quote(m.Guest))
	}
	config.WriteString(" )\n")
	var log bytes.Buffer
	err = roomette.Run(ctx, roomette.Config{
		Kernel:  kernel,
		Network: network,
		Disks: []roomette.Disk{
			image,
			// Ordered flushes preserve file system consistency without waiting
			// for the physical disk cache on each guest flush.
			{File: dataFile, Size: stat.Size(), Sync: roomette.SyncOrdered},
		},
		InitFiles: map[string][]byte{
			"kw/layer/usr/local/bin/":         nil,
			"kw/layer/usr/local/bin/xdg-open": xdgOpenScript(roomette.GatewayIP, guestOpenPort),
			"kw/layer/usr/local/sbin/":        nil,
			"kw/layer/usr/local/sbin/kw-init": initScript,
			"mola-config":                     []byte(config.String()),
			"mola-session":                    sessionScript,
			"mola-launch":                     launchScript,
			"mola-ports":                      portsScript,
			"mola-relay":                      relayScript,
			"etc/inittab":                     []byte("::sysinit:/bin/sh /mola-rescue\n"),
			"mola-rescue":                     []byte("echo 'Could not mount Debian' >&2\n/bin/busybox cat /run/kw-base >&2\nexec /bin/busybox halt -f\n"),
		},
		Console: &log,
	})
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	if err == nil && !stopping.Load() {
		err = errors.New("Debian stopped unexpectedly")
	}
	if err != nil {
		return fmt.Errorf("%w\n%s", err, strings.TrimSpace(log.String()))
	}
	return nil
}
