package loopshell_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/loop-shell"
)

func TestEmbeddedSession(t *testing.T) {
	if testing.Short() {
		t.Skip("guest boot")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	var output bytes.Buffer
	cfg := loopshell.Config{
		HomeDir: t.TempDir(), StateDir: t.TempDir(), Dir: "/tmp",
		Stdin: strings.NewReader("from caller"), Stdout: &output, Stderr: &output,
	}
	code, err := loopshell.Run(ctx, cfg, "bash", "-c",
		`cat > "$HOME/shared" && pwd && echo diagnostic >&2 && exit 23`)
	if err != nil || code != 23 || !strings.Contains(output.String(), "/tmp\n") || !strings.Contains(output.String(), "diagnostic\n") {
		t.Fatalf("Run returned %d, %v with output %q", code, err, &output)
	}
	if b, err := os.ReadFile(filepath.Join(cfg.HomeDir, "shared")); err != nil || string(b) != "from caller" {
		t.Fatalf("shared file = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(cfg.StateDir, "data.ext4")); err != nil {
		t.Fatal(err)
	}
}

func TestCancelWithOpenInput(t *testing.T) {
	if testing.Short() {
		t.Skip("guest boot")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	ready, output := io.Pipe()
	defer ready.Close()
	defer output.Close()
	go func() {
		var b [1]byte
		if _, err := ready.Read(b[:]); err == nil {
			cancel()
		}
	}()
	cfg := loopshell.Config{HomeDir: t.TempDir(), StateDir: t.TempDir(), Stdin: r, Stdout: output}
	_, err = loopshell.Run(ctx, cfg, "bash", "-c", "printf R; sleep 300")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run returned %v", err)
	}
	if _, err := w.Write([]byte("next")); err != nil {
		t.Fatal(err)
	}
	var b [4]byte
	if _, err := io.ReadFull(r, b[:]); err != nil || string(b[:]) != "next" {
		t.Fatalf("caller input after Run = %q, %v", b, err)
	}
}
