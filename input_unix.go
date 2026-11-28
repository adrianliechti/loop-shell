//go:build !windows

package loopshell

import (
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// Wake a blocked terminal or pipe read when the container exits, without
// closing the caller's stdin. Regular files can also be polled.
func copyFileInput(ctx context.Context, dst io.Writer, input *os.File) error {
	wake, signal, err := os.Pipe()
	if err != nil {
		return err
	}
	defer wake.Close()
	defer signal.Close()
	stop := context.AfterFunc(ctx, func() { signal.Write([]byte{1}) })
	defer stop()
	fds := []unix.PollFd{{Fd: int32(input.Fd()), Events: unix.POLLIN}, {Fd: int32(wake.Fd()), Events: unix.POLLIN}}
	return copyInputBytes(ctx, dst, func(b []byte) (int, error) {
		for {
			_, err := unix.Poll(fds, -1)
			if errors.Is(err, unix.EINTR) {
				continue
			}
			if err != nil {
				return 0, err
			}
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			return input.Read(b)
		}
	})
}
