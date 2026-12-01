package shell

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/adrianliechti/mola/internal/hostfs"
	"github.com/adrianliechti/roomette"
	"golang.org/x/crypto/ssh"
)

type services struct {
	wg sync.WaitGroup
}

// Each listener accepts one connection from the guest's private network.
// Passing port zero allocates a separate port for a session stream.
func (s *services) serve(ctx context.Context, network *roomette.Network, port uint16, handler func(net.Conn) error) (uint16, <-chan error, error) {
	ln, err := network.Listen(port)
	if err != nil {
		return 0, nil, err
	}
	done := make(chan error, 1)
	s.wg.Go(func() {
		stop := context.AfterFunc(ctx, func() { ln.Close() })
		c, err := ln.Accept()
		stop()
		ln.Close()
		if err == nil {
			defer c.Close()
			stop = context.AfterFunc(ctx, func() {
				c.SetDeadline(time.Now())
				c.Close()
			})
			defer stop()
			err = handler(c)
		}
		done <- err
	})
	return uint16(ln.Addr().(*net.TCPAddr).Port), done, nil
}

func sharePort(i int) uint16 { return 564 + uint16(i) }

func (s *services) startGuest(ctx context.Context, cancel context.CancelCauseFunc, n *roomette.Network, mounts []hostfs.Mount, state *hostfs.State, launch <-chan uint16, stopping *atomic.Bool) error {
	for i, m := range mounts {
		share := &hostfs.Share{Mount: m, All: mounts, State: state}
		_, _, err := s.serve(ctx, n, sharePort(i), func(c net.Conn) error { return share.Serve(c) })
		if err != nil {
			return err
		}
	}
	if _, _, err := s.serve(ctx, n, guestPortsPort, func(c net.Conn) error { return forwardPorts(ctx, n, c) }); err != nil {
		return err
	}
	opener, err := n.Listen(guestOpenPort)
	if err != nil {
		return err
	}
	s.wg.Go(func() { serveOpen(ctx, opener, mounts) })
	_, _, err = s.serve(ctx, n, guestControlPort, func(c net.Conn) error {
		for {
			select {
			case port := <-launch:
				if port == 0 {
					stopping.Store(true)
				}
				if _, err := fmt.Fprintln(c, port); err != nil {
					cancel(fmt.Errorf("send guest control message: %w", err))
					return err
				}
				if port == 0 {
					return nil
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})
	return err
}

type windowSize struct {
	Rows, Cols uint32
}

type sessionRequest struct {
	Guest    [32]byte
	Dir      []byte
	Term     string
	Terminal bool
	Size     windowSize
	Command  [][]byte
	// Env holds NAME=value settings from the host, such as LANG.
	Env []string
}

func (g *guest) session(request sessionRequest, in io.Reader, ch ssh.Channel, requests <-chan *ssh.Request) (int, error) {
	ctx, cancel := context.WithCancel(g.ctx)
	defer cancel()
	sizes := make(chan windowSize, 1)
	go func() {
		for {
			select {
			case req, ok := <-requests:
				if !ok {
					cancel()
					return
				}
				var size windowSize
				if req.Type == "window-change" && ssh.Unmarshal(req.Payload, &size) == nil && size.Rows > 0 && size.Cols > 0 {
					// A terminal only needs the latest size while the guest boots.
					select {
					case <-sizes:
					default:
					}
					sizes <- size
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	select {
	case <-g.ready:
	case <-ctx.Done():
		return 1, context.Cause(ctx)
	}
	if ctx.Err() != nil {
		return 1, context.Cause(ctx)
	}
	var s services
	stdin, _, err := s.serve(ctx, g.network, 0, func(c net.Conn) error {
		_, err := io.Copy(c, in)
		return err
	})
	if err != nil {
		return 1, err
	}
	stdout, outDone, err := s.serve(ctx, g.network, 0, func(c net.Conn) error {
		_, err := io.Copy(ch, c)
		return err
	})
	if err != nil {
		return 1, err
	}
	stderr, errDone, err := s.serve(ctx, g.network, 0, func(c net.Conn) error {
		_, err := io.Copy(ch.Stderr(), c)
		return err
	})
	if err != nil {
		return 1, err
	}
	var config strings.Builder
	fmt.Fprintf(&config, "workdir=%s\nexport TERM=%s\n", quote(string(request.Dir)), quote(request.Term))
	for _, kv := range request.Env {
		// The guest evaluates the names, so only plain names pass.
		if name, value, ok := strings.Cut(kv, "="); ok && envName.MatchString(name) && !strings.ContainsRune(value, 0) {
			fmt.Fprintf(&config, "export %s=%s\n", name, quote(value))
		}
	}
	fmt.Fprintf(&config, "stdin_port=%d stdout_port=%d stderr_port=%d\n", stdin, stdout, stderr)
	if request.Terminal {
		fmt.Fprintf(&config, "terminal=yes rows=%d cols=%d\n", request.Size.Rows, request.Size.Cols)
	} else {
		fmt.Fprintln(&config, "terminal=no")
	}
	config.WriteString("command=(")
	for _, arg := range request.Command {
		config.WriteByte(' ')
		config.WriteString(quote(string(arg)))
	}
	config.WriteString(" )\n\x00")

	var code int
	port, status, err := s.serve(ctx, g.network, 0, func(c net.Conn) error {
		if _, err := io.WriteString(c, config.String()); err != nil {
			return err
		}
		resizeCtx, stop := context.WithCancel(ctx)
		defer stop()
		if request.Terminal {
			go func() {
				for {
					select {
					case size := <-sizes:
						if _, err := fmt.Fprintf(c, "%d %d\n", size.Rows, size.Cols); err != nil {
							return
						}
					case <-resizeCtx.Done():
						return
					}
				}
			}()
		}
		line, err := bufio.NewReader(io.LimitReader(c, 256)).ReadString('\n')
		if err != nil {
			return fmt.Errorf("read Debian session status: %w", err)
		}
		line = strings.TrimSpace(line)
		if message, ok := strings.CutPrefix(line, "error "); ok {
			return fmt.Errorf("Debian session setup failed %s", message)
		}
		code, err = strconv.Atoi(line)
		if err != nil || code < 0 || code > 255 {
			return errors.New("Debian session setup failed")
		}
		return nil
	})
	if err != nil {
		return 1, err
	}
	select {
	case g.launch <- port:
	case <-ctx.Done():
		return 1, context.Cause(ctx)
	}
	for _, done := range []<-chan error{status, outDone, errDone} {
		select {
		case err := <-done:
			if err != nil {
				return 1, err
			}
		case <-ctx.Done():
			return 1, context.Cause(ctx)
		}
	}
	return code, nil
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
