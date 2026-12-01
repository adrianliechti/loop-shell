package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("MOLA_TEST_CLI") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func guestCommand(t *testing.T, state, home string, args ...string) *exec.Cmd {
	t.Helper()
	if testing.Short() {
		t.Skip("guest boot")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	t.Cleanup(cancel)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, append([]string{"--home", home}, args...)...)
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "MOLA_TEST_CLI=1", "MOLA_HOME="+state, "TERM=xterm",
		"ROOMETTE_DISTRO=", "ROOMETTE_DIR=", "ROOMETTE_KERNEL=")
	return cmd
}

func TestDebianShell(t *testing.T) {
	base := t.TempDir()
	home, state := filepath.Join(base, "host home"), filepath.Join(base, "state")
	work := filepath.Join(home, "project's files")
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "shared"), []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	linkAllowed := os.Symlink("shared", filepath.Join(home, "probe-link")) == nil
	const script = `set -eu
. /etc/os-release
test "$ID" = debian
test "$(cat /sys/block/wda/ro)" = 1
test "$HOME" = /home/user
test "$(id -u)" = 1000
test -z "$(find /var/lib/apt/lists /var/cache/apt -type f -print -quit)"
apt-config dump | grep -Fqx 'Dir::Cache::srcpkgcache "";'
apt-config dump | grep -Fqx 'Dir::Cache::pkgcache "";'
dpkg-query -W bash >/dev/null
test "$(cat ~/shared)" = before
printf '%s\n' "$PWD"
IFS= read -r data
test "$(cat ~/shared)" = after
printf '%s' "$data" > "$1"
if [[ $2 == true ]]; then
    ln -s "$HOME/shared" shared-link
    test "$(cat shared-link)" = after
fi
printf persistent | sudo -n tee /var/tmp/mola-test >/dev/null
printf diagnostic >&2
exit 37`
	file := "file with ' and $ and spaces"
	cmd := guestCommand(t, state, home, "-c", script, "bash", file, fmt.Sprint(linkAllowed))
	cmd.Dir = work
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	r := bufio.NewReader(out)
	line, err := r.ReadString('\n')
	if err != nil || line != "/home/user/project's files\n" {
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatalf("startup %q: %v\n%s", line, err, &stderr)
	}
	if err = os.WriteFile(filepath.Join(home, "shared"), []byte("after"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = fmt.Fprintln(in, "through stdin"); err != nil {
		t.Fatal(err)
	}
	in.Close()
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 37 || stderr.String() != "diagnostic" {
		t.Fatalf("exit %v, stderr %q", err, &stderr)
	}
	data, err := os.ReadFile(filepath.Join(work, file))
	if err != nil || string(data) != "through stdin" {
		t.Fatalf("host file %q: %v", data, err)
	}
	if linkAllowed {
		data, err = os.ReadFile(filepath.Join(work, "shared-link"))
		if err != nil || string(data) != "after" {
			t.Fatalf("host symlink %q: %v", data, err)
		}
	}
	next := guestCommand(t, state, home, "--", "cat", "/var/tmp/mola-test")
	data, err = next.CombinedOutput()
	if err != nil || string(data) != "persistent" {
		t.Fatalf("second boot %q: %v", data, err)
	}
}

func TestConcurrentShells(t *testing.T) {
	state, home := t.TempDir(), t.TempDir()
	start := func(script, ready string) (*exec.Cmd, io.WriteCloser) {
		t.Helper()
		cmd := guestCommand(t, state, home, "-c", script)
		cmd.Stderr = os.Stderr
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
		})
		line, err := bufio.NewReader(out).ReadString('\n')
		if err != nil || line != ready+"\n" {
			t.Fatalf("session ready: %q, %v, want %q", line, err, ready)
		}
		return cmd, in
	}
	resume := func(in io.Writer) {
		t.Helper()
		if _, err := fmt.Fprintln(in, "continue"); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(cmd *exec.Cmd, want int) {
		t.Helper()
		var exit *exec.ExitError
		if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != want {
			t.Fatalf("session exit: %v, want %d", err, want)
		}
	}

	first, firstInput := start(`set -eu
printf first | sudo -n tee /var/tmp/mola-first >/dev/null
: > "$HOME/mola-appends"
echo first-ready
read -r _
test "$(cat /var/tmp/mola-second)" = second
for path in /var/tmp/mola-appends "$HOME/mola-appends"; do
    for ((i = 0; i < 128; i++)); do printf 'first\n'; done >> "$path"
done
printf closed | sudo -n tee /var/tmp/mola-first >/dev/null
exit 17`, "first-ready")
	second, secondInput := start(`set -eu
test "$(cat /var/tmp/mola-first)" = first
printf second | sudo -n tee /var/tmp/mola-second >/dev/null
echo second-ready
read -r _
for path in /var/tmp/mola-appends "$HOME/mola-appends"; do
    for ((i = 0; i < 128; i++)); do printf 'second\n'; done >> "$path"
done
read -r _
test "$(cat /var/tmp/mola-first)" = closed
for path in /var/tmp/mola-appends "$HOME/mola-appends"; do
    test "$(grep -Fxc first "$path")" = 128
    test "$(grep -Fxc second "$path")" = 128
done
exit 29`, "second-ready")
	resume(firstInput)
	resume(secondInput)
	firstInput.Close()
	finish(first, 17)
	resume(secondInput)
	secondInput.Close()
	finish(second, 29)
	if _, err := os.Stat(filepath.Join(state, "session.json")); !os.IsNotExist(err) {
		t.Fatalf("guest endpoint after both shells exit: %v", err)
	}
}
