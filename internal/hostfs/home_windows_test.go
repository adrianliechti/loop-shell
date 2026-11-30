package hostfs

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/windows"
)

func TestReaddirProtectedProfileEntries(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	for _, name := range []string{"A", "Z"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	run("cmd.exe", "/d", "/c", "mklink", "/J", "Application Data", "A")
	run("cmd.exe", "/d", "/c", "mklink", "/J", "J", "Z")
	run("icacls.exe", "Application Data", "/L", "/deny", "*S-1-1-0:(RD)")
	t.Cleanup(func() { run("icacls.exe", "Application Data", "/L", "/remove:d", "*S-1-1-0") })

	// A loaded user profile can also contain files held without read sharing.
	path, err := windows.UTF16PtrFromString(filepath.Join(dir, "NTUSER.DAT"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ, 0, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	n := &node{s: &Share{Mount: Mount{Root: root}}, path: "."}
	if _, _, err := n.Walk([]string{"Application Data"}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("direct lookup of denied junction: %v", err)
	}
	for _, count := range []uint32{4096, 26} {
		var names []string
		var offset uint64
		for {
			page, err := n.Readdir(offset, count)
			if err != nil {
				t.Fatal(err)
			}
			if len(page) == 0 {
				break
			}
			for _, e := range page {
				if e.Offset <= offset {
					t.Fatalf("directory offset did not advance past %d", offset)
				}
				offset = e.Offset
				names = append(names, e.Name)
			}
		}
		if !slices.Equal(names, []string{".", "..", "A", "J", "Z"}) {
			t.Fatalf("listing with %d bytes per request: %q", count, names)
		}
	}
}
