package loopshell

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/adrianliechti/go-unkernel"
)

//go:embed assets/release.txt
var bundledRelease string

func TestBundledAssetsMatchRelease(t *testing.T) {
	tag, sourceSHA := unkernel.Release()
	pin := strings.Fields(bundledRelease)
	if len(pin) != 3 || pin[0] != tag || pin[1] != sourceSHA {
		t.Fatalf("bundled Debian source pin is %q, want %s %s", bundledRelease, tag, sourceSHA)
	}
	kernel, err := loadKernel("")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kernel, unkernel.Bundle) {
		t.Fatalf("bundled kernel differs from go-unkernel release %s", tag)
	}

	t.Setenv("UNKERNEL_DISTRO", "")
	t.Setenv("UNKERNEL_DIR", "")
	disk, err := openDebianDisk()
	if err != nil {
		t.Fatal(err)
	}
	if disk.Image == nil || disk.File != nil {
		t.Fatal("expected the Debian disk to be backed by the executable")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.NewSectionReader(disk.Image, 0, disk.Size)); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != pin[2] {
		t.Fatalf("assets/debian.erofs SHA-256 is %s, want %s for %s", got, pin[2], tag)
	}
}
