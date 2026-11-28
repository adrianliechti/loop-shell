package loopshell

import (
	"context"
	"io"
)

func copyInputBytes(ctx context.Context, dst io.Writer, read func([]byte) (int, error)) error {
	buf := make([]byte, 32*1024)
	for ctx.Err() == nil {
		n, err := read(buf)
		if n > 0 {
			if _, e := dst.Write(buf[:n]); e != nil {
				// The guest can finish without consuming all of stdin.
				return nil
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}
