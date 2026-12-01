package shell

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"

	"github.com/adrianliechti/roomette"
)

// The guest's read-only root: Debian, which assets/build.sh builds with
// Docker from the Dockerfile there. The kernel is the one Roomette embeds.
//
//go:embed assets/debian.erofs
var debianImage string

func stateDir(dir string) (string, error) {
	if dir == "" {
		dir = os.Getenv("MOLA_HOME")
	}
	if dir == "" {
		base, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, ".mola")
	}
	return dir, os.MkdirAll(dir, 0700)
}

func openDebianDisk(path string) (roomette.Disk, error) {
	if path == "" {
		image := strings.NewReader(debianImage)
		return roomette.Disk{Image: image, Size: (image.Size() + 511) &^ 511}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return roomette.Disk{}, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return roomette.Disk{}, err
	}
	return roomette.Disk{File: f, Size: (info.Size() + 511) &^ 511, ReadOnly: true}, nil
}

func atomicFile(path string, fill func(*os.File) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".partial-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = fill(f)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func dataDisk(state string, kernel []byte) (string, error) {
	path := filepath.Join(state, "data.ext4")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return path, err
	}
	template, err := roomette.DataDiskTemplate(kernel)
	if err != nil {
		return "", err
	}
	return path, atomicFile(path, func(f *os.File) error {
		if err := sizeSparseDisk(f, 4<<30); err != nil {
			return err
		}
		return roomette.Seed(f, template)
	})
}
