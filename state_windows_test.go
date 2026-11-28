package loopshell

import (
	"path/filepath"
	"testing"
)

func TestWindowsStateDirectory(t *testing.T) {
	base := t.TempDir()
	profile := filepath.Join(base, "Test Üser")
	t.Setenv("USERPROFILE", profile)
	t.Setenv("LOOP_SHELL_HOME", "")

	dir, err := stateDir("")
	if err != nil || dir != filepath.Join(profile, ".loop") {
		t.Fatalf("default state directory: %q, %v", dir, err)
	}
	override := filepath.Join(base, "explicit state")
	t.Setenv("LOOP_SHELL_HOME", override)
	if dir, err := stateDir(""); err != nil || dir != override {
		t.Fatalf("overridden state directory: %q, %v", dir, err)
	}
}
