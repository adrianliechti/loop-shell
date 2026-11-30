package hostfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSymlinksAcrossMounts(t *testing.T) {
	// Like a Windows profile, the home lies inside the C: drive.
	base := t.TempDir()
	drive := filepath.Join(base, "c")
	home := filepath.Join(drive, "home")
	other := filepath.Join(base, "d")
	for _, dir := range []string{home, other} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if os.Symlink("probe", filepath.Join(base, "probe")) != nil {
		t.Skip("host does not permit symlinks")
	}
	var mounts []Mount
	for _, m := range []Mount{{Guest: "/home/user"}, {Guest: "/mnt/c"}, {Guest: "/mnt/d"}} {
		dir := map[string]string{"/home/user": home, "/mnt/c": drive, "/mnt/d": other}[m.Guest]
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		m.Root = root
		mounts = append(mounts, m)
	}
	inHome := &node{s: &Share{Mount: mounts[0], All: mounts}, path: "."}
	inD := &node{s: &Share{Mount: mounts[2], All: mounts}, path: "."}
	if err := os.Symlink(filepath.Join(drive, "tools"), filepath.Join(home, "tools")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		dir           *node
		target, host  string
		hostDir, name string
	}{
		{inHome, "/mnt/d/data", filepath.Join(other, "data"), home, "to-d"},
		{inD, "/home/user/notes", filepath.Join(home, "notes"), other, "to-home"},
		{inHome, "/etc/hosts", filepath.FromSlash("/etc/hosts"), home, "outside"},
	} {
		if _, err := tc.dir.Symlink(tc.target, tc.name, 0, 0); err != nil {
			t.Fatalf("symlink %s: %v", tc.name, err)
		}
		if got, err := os.Readlink(filepath.Join(tc.hostDir, tc.name)); err != nil || got != tc.host {
			t.Errorf("host target of %s = %q, %v; want %q", tc.name, got, err, tc.host)
		}
	}
	for dir, links := range map[*node]map[string]string{
		inHome: {"to-d": "/mnt/d/data", "tools": "/mnt/c/tools", "outside": "/etc/hosts"},
		inD:    {"to-home": "/home/user/notes"},
	} {
		for name, want := range links {
			_, f, err := dir.Walk([]string{name})
			if err != nil {
				t.Fatalf("walk %s: %v", name, err)
			}
			if got, err := f.Readlink(); err != nil || got != want {
				t.Errorf("readlink %s = %q, %v; want %q", name, got, err, want)
			}
		}
	}
}
