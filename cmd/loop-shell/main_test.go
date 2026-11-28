package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("LOOP_SHELL_TEST_CLI") == "1" {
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
	cmd.Env = append(os.Environ(), "LOOP_SHELL_TEST_CLI=1", "LOOP_SHELL_HOME="+state, "TERM=xterm",
		"UNKERNEL_DISTRO=", "UNKERNEL_DIR=", "UNKERNEL_KERNEL=")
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
printf persistent | sudo -n tee /var/tmp/loop-shell-test >/dev/null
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
	next := guestCommand(t, state, home, "--", "cat", "/var/tmp/loop-shell-test")
	data, err = next.CombinedOutput()
	if err != nil || string(data) != "persistent" {
		t.Fatalf("second boot %q: %v", data, err)
	}
}
