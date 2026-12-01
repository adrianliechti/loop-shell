package shell

import (
	"os"

	"golang.org/x/sys/windows"
)

func enableTerminalOutput(out *os.File) (func(), error) {
	h := windows.Handle(out.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return nil, err
	}
	vt := mode | windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
	// tmux uses line feeds to move down without changing columns in split panes.
	if err := windows.SetConsoleMode(h, vt|windows.DISABLE_NEWLINE_AUTO_RETURN); err != nil {
		if err != windows.ERROR_INVALID_PARAMETER {
			return nil, err
		}
		// Older consoles may support VT output without this flag.
		if err := windows.SetConsoleMode(h, vt); err != nil {
			return nil, err
		}
	}
	return func() { windows.SetConsoleMode(h, mode) }, nil
}
