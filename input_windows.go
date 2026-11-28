package loopshell

import (
	"context"
	"io"
	"os"
	"runtime"
	"time"

	"golang.org/x/sys/windows"
)

var cancelSynchronousIO = windows.NewLazySystemDLL("kernel32.dll").NewProc("CancelSynchronousIo")

// Windows console input and inherited pipe handles use synchronous reads.
// Pin those reads to one thread so cancellation targets just this input pump.
func copyFileInput(ctx context.Context, dst io.Writer, input *os.File) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const threadTerminate = 0x0001 // required by CancelSynchronousIo
	thread, err := windows.OpenThread(threadTerminate, false, windows.GetCurrentThreadId())
	if err != nil {
		return err
	}
	defer windows.CloseHandle(thread)
	done := make(chan struct{})
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		// Retry if cancellation raced with entering ReadFile or ReadConsole.
		t := time.NewTicker(10 * time.Millisecond)
		defer t.Stop()
		for {
			cancelSynchronousIO.Call(uintptr(thread))
			// os.Pipe may also supply an overlapped handle.
			windows.CancelIoEx(windows.Handle(input.Fd()), nil)
			select {
			case <-done:
				return
			case <-t.C:
			}
		}
	})
	defer func() {
		close(done)
		if !stop() {
			<-stopped
		}
	}()
	return copyInputBytes(ctx, dst, input.Read)
}
