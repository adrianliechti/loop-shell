package shell

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/adrianliechti/mola/internal/hostfs"
)

func TestMappedDir(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "drive", "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	var mounts []hostfs.Mount
	for _, m := range []struct{ guest, host string }{{"/home/user", home}, {"/mnt/c", filepath.Dir(home)}} {
		root, err := os.OpenRoot(m.host)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		mounts = append(mounts, hostfs.Mount{Guest: m.guest, Root: root})
	}
	for host, guest := range map[string]string{
		home:                                    "/home/user",
		filepath.Join(home, "src", "two words"): "/home/user/src/two words",
		filepath.Join(base, "drive", "other"):   "/mnt/c/other",
		filepath.Join(base, "drive"):            "/mnt/c",
		base:                                    "/home/user",
	} {
		if got := mappedDir(mounts, host); got != guest {
			t.Errorf("mappedDir(%q) = %q, want %q", host, got, guest)
		}
	}
}
