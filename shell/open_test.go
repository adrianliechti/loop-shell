package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/adrianliechti/mola/internal/hostfs"
)

func TestOpenOnHost(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "report.html"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	mounts := []hostfs.Mount{{Guest: hostfs.Mountpoint, Root: root}}
	var opened []string
	openHost = func(target string) error {
		opened = append(opened, target)
		return nil
	}
	t.Cleanup(func() { openHost = hostOpen })
	for target, want := range map[string]string{
		"https://example.com/a?b=c":      "https://example.com/a?b=c",
		"HTTP://example.com":             "HTTP://example.com",
		"mailto:someone@example.com":     "mailto:someone@example.com",
		"/home/user/report.html":         filepath.Join(home, "report.html"),
		"/home/user":                     home,
		"ftp://example.com/file":         "links of this kind",
		"vscode://file/x":                "links of this kind",
		"/etc/passwd":                    "not in a directory shared",
		"/home/user/missing.txt":         "does not exist",
		"/home/user/../../../etc/passwd": "not in a directory shared",
	} {
		opened = nil
		err := openOnHost(mounts, target)
		switch {
		case err == nil && (len(opened) != 1 || opened[0] != want):
			t.Errorf("%s opened %q, want %q", target, opened, want)
		case err != nil && (opened != nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: %v (opened %q), want an error about %q", target, err, opened, want)
		}
	}
}
