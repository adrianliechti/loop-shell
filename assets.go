package loopshell

import (
	"compress/gzip"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/adrianliechti/go-unkernel"
)

//go:embed assets/debian.erofs
var debianImage string

//go:embed assets/unkernel.wasm.gz
var kernelGZIP string

func stateDir(dir string) (string, error) {
	if dir == "" {
		dir = os.Getenv("LOOP_SHELL_HOME")
	}
	if dir == "" {
		base, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, ".loop")
	}
	return dir, os.MkdirAll(dir, 0700)
}

func openDebianDisk() (unkernel.Disk, error) {
	path := os.Getenv("UNKERNEL_DISTRO")
	if dir := os.Getenv("UNKERNEL_DIR"); path == "" && dir != "" {
		path = filepath.Join(dir, "vendor", "build", "distro", "debian.erofs")
	}
	if path == "" {
		image := strings.NewReader(debianImage)
		return unkernel.Disk{Image: image, Size: (image.Size() + 511) &^ 511}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return unkernel.Disk{}, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return unkernel.Disk{}, err
	}
	return unkernel.Disk{File: f, Size: (info.Size() + 511) &^ 511, ReadOnly: true}, nil
}

func loadKernel(path string) ([]byte, error) {
	if path != "" {
		return os.ReadFile(path)
	}
	r, err := gzip.NewReader(strings.NewReader(kernelGZIP))
	if err != nil {
		return nil, fmt.Errorf("open embedded kernel: %w", err)
	}
	defer r.Close()
	kernel, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("decompress embedded kernel: %w", err)
	}
	return kernel, nil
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
	template, err := unkernel.Section(kernel, "unkernel.datadisk")
	if err != nil {
		return "", err
	}
	return path, atomicFile(path, func(f *os.File) error {
		if err := sizeSparseDisk(f, 4<<30); err != nil {
			return err
		}
		return unkernel.Seed(f, template)
	})
}
