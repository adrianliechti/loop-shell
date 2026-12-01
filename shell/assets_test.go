package shell

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io"
	"strings"
	"testing"
)

// The SHA-256 of assets/debian.erofs as build.sh last made it.
//
//go:embed assets/debian.erofs.sha256
var bundledImageSum string

func TestBundledAssetsMatchBuild(t *testing.T) {
	pin := strings.Fields(bundledImageSum)
	if len(pin) != 2 || pin[1] != "debian.erofs" {
		t.Fatalf("assets/debian.erofs.sha256 is %q, want SHA256 debian.erofs", bundledImageSum)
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
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != pin[0] {
		t.Fatalf("assets/debian.erofs SHA-256 is %s, want %s: run assets/build.sh", got, pin[0])
	}
}
