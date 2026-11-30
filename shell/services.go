package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"sync"
	"time"

	"github.com/adrianliechti/go-unkernel"
	"github.com/adrianliechti/mola/internal/hostfs"
	"github.com/hugelgupf/p9/p9"
	"golang.org/x/term"
)

// Each service accepts one connection from the private network of one guest.
func (s *services) serve(ctx context.Context, network *unkernel.Network, port uint16, handler func(net.Conn) error) (<-chan error, error) {
	ln, err := network.Listen(port)
	if err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	s.wg.Go(func() {
		stop := context.AfterFunc(ctx, func() { ln.Close() })
		c, err := ln.Accept()
		stop()
		ln.Close()
		if err == nil {
			stop = context.AfterFunc(ctx, func() { c.SetDeadline(time.Now()); c.Close() })
			err = handler(c)
			stop()
			c.Close()
		}
		done <- err
	})
	return done, nil
}

func terminalSize(terminal *os.File) (cols, rows int) {
	cols, rows, err := term.GetSize(int(terminal.Fd()))
	if err != nil || cols <= 0 || rows <= 0 {
		return 80, 24
	}
	return cols, rows
}

func resize(ctx context.Context, c net.Conn, terminal *os.File) error {
	w, h := 0, 0
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		cols, rows := terminalSize(terminal)
		if cols != w || rows != h {
			if _, err := fmt.Fprintf(c, "%d %d\n", rows, cols); err != nil {
				return err
			}
			w, h = cols, rows
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

type services struct {
	wg             sync.WaitGroup
	stdout, stderr <-chan error
}

// sharePort serves mounts[i]: the home on the standard 9P port, then drives.
func sharePort(i int) uint16 { return 564 + uint16(i) }

func (s *services) start(ctx context.Context, cancel context.CancelCauseFunc, n *unkernel.Network, mounts []hostfs.Mount, cfg Config, terminal *os.File) error {
	for i, m := range mounts {
		server := p9.NewServer(&hostfs.Share{Mount: m, All: mounts})
		_, err := s.serve(ctx, n, sharePort(i), func(c net.Conn) error { return server.Handle(c, c) })
		if err != nil {
			return err
		}
	}
	_, err := s.serve(ctx, n, 10000, func(c net.Conn) error {
		var err error
		if f, ok := cfg.Stdin.(*os.File); ok {
			err = copyFileInput(ctx, c, f)
		} else {
			err = copyInputBytes(ctx, c, cfg.Stdin.Read)
		}
		if err != nil {
			cancel(fmt.Errorf("read stdin: %w", err))
		}
		return err
	})
	if err != nil {
		return err
	}
	// An embedding CLI may capture both streams in the same bytes.Buffer.
	if reflect.ValueOf(cfg.Stdout).Comparable() && cfg.Stdout == cfg.Stderr {
		w := &lockedWriter{w: cfg.Stdout}
		cfg.Stdout, cfg.Stderr = w, w
	}
	output := func(w io.Writer) func(net.Conn) error {
		return func(c net.Conn) error {
			_, err := io.Copy(w, c)
			if err != nil && !errors.Is(err, net.ErrClosed) {
				cancel(fmt.Errorf("stream guest output: %w", err))
			}
			return err
		}
	}
	s.stdout, err = s.serve(ctx, n, 10001, output(cfg.Stdout))
	if err != nil {
		return err
	}
	s.stderr, err = s.serve(ctx, n, 10002, output(cfg.Stderr))
	if err == nil && terminal != nil {
		_, err = s.serve(ctx, n, 10003, func(c net.Conn) error { return resize(ctx, c, terminal) })
	}
	return err
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(p)
}

func (s *services) drain(ctx context.Context) error {
	for _, done := range []<-chan error{s.stdout, s.stderr} {
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, net.ErrClosed) {
				return err
			}
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	return nil
}
