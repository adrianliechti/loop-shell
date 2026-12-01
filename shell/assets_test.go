package shell

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/adrianliechti/roomette"
)

// The upstream unkernel release tag, the SHA-256 of its debian.erofs and the
// SHA-256 of the cleaned image in assets/debian.erofs. Roomette does not pin a
// Debian image, so this file is the source pin for rebuild.sh.
//
//go:embed assets/release.txt
var bundledRelease string

func TestBundledAssetsMatchRelease(t *testing.T) {
	pin := strings.Fields(bundledRelease)
	if len(pin) != 3 {
		t.Fatalf("assets/release.txt is %q, want TAG UPSTREAM_SHA256 IMAGE_SHA256", bundledRelease)
	}
	kernel, err := loadKernel("")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kernel, roomette.Bundle) {
		t.Fatal("assets/roomette.wasm.gz differs from the pinned Roomette bundle")
	}

	t.Setenv("ROOMETTE_DISTRO", "")
	disk, err := openDebianDisk("")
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
		t.Fatalf("assets/debian.erofs SHA-256 is %s, want %s for %s", got, pin[2], pin[0])
	}
}
