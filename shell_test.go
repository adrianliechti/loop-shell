package loopshell

import (
	"path/filepath"
	"testing"
)

func TestMappedDir(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	for host, guest := range map[string]string{
		home:                                    "/home/user",
		filepath.Join(home, "src", "two words"): "/home/user/src/two words",
		filepath.Join(base, "home-other"):       "/home/user",
		base:                                    "/home/user",
	} {
		if got := mappedDir(home, host); got != guest {
			t.Errorf("mappedDir(%q) = %q, want %q", host, got, guest)
		}
	}
}
