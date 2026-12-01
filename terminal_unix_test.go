//go:build unix

package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/creack/pty"
)

func TestInteractiveBash(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("PS1='mola-test> '\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := guestCommand(t, t.TempDir(), home)
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 30, Cols: 90})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := bufio.NewReader(f)
	expect := func(want string) {
		t.Helper()
		var b strings.Builder
		for {
			v, err := r.ReadByte()
			if err != nil {
				t.Fatalf("waiting for %q: %v; terminal %q", want, err, b.String())
			}
			b.WriteByte(v)
			if strings.HasSuffix(b.String(), want) {
				return
			}
		}
	}
	send := func(s string) {
		t.Helper()
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	expect("mola-test> ")
	send("stty size\r")
	expect("30 90\r\n")
	if err = pty.Setsize(f, &pty.Winsize{Rows: 42, Cols: 110}); err != nil {
		t.Fatal(err)
	}
	// Wait in the guest until it receives the asynchronous resize.
	send("until [ \"$(stty size)\" = '42 110' ]; do sleep 0.1; done; printf 'SIZE-%s\\n' ready\r")
	expect("SIZE-ready\r\n")
	expect("mola-test> ")
	// Signal the test only after Bash has given the child the foreground.
	send("sh -c 'printf \"JOB-%s\\n\" started; exec sleep 30'\r")
	expect("JOB-started\r\n")
	send("\x03")
	expect("mola-test> ")
	send("printf 'STATUS-%d\\n' \"$?\"\r")
	expect("STATUS-130\r\n")
	expect("mola-test> ")
	// Exiting tmux's last pane must leave the outer PTY usable.
	send("tmux -L mola-test -f /dev/null new-session env 'PS1=PANE-\\u-$?> ' bash --noprofile --norc -i\r")
	expect("PANE-user-0>")
	send("\x03")
	expect("PANE-user-130>")
	send("exit\r")
	expect("[exited]")
	expect("mola-test> ")
	send("printf 'OUTER-%s\\n' ready\r")
	expect("OUTER-ready\r\n")
	expect("mola-test> ")
	send("exit 23\r")
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("terminal exit: %v", err)
	}
}
