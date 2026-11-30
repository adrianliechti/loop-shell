package hostfs

import (
	"errors"
	"hash/fnv"
	"io/fs"
	"strings"
	"syscall"
	"time"

	"github.com/hugelgupf/p9/p9"
	"golang.org/x/sys/windows"
)

func isAccessDenied(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

func fileID(n *node, fi fs.FileInfo) (uint64, error) {
	// Go reports NTFS junctions as irregular files. Reopening one to get
	// its ID would follow the target during a lookup of the link itself.
	if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return pathID(n.path), nil
	}
	f := n.file
	if f == nil {
		var err error
		f, err = n.s.Root.Open(n.path)
		// Some profile junctions and ACL-protected files permit listing
		// metadata but deny a read handle. Keep the directory enumerable.
		if errors.Is(err, fs.ErrPermission) {
			return pathID(n.path), nil
		}
		if err != nil {
			return 0, err
		}
		defer f.Close()
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return 0, err
	}
	return uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow), nil
}

func pathID(path string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(strings.ToLower(path)))
	return h.Sum64()
}

func hostAttributes(fi fs.FileInfo, a *p9.Attr, valid *p9.AttrMask) {
	// Windows has no POSIX execute bit. Let Linux run a readable script
	// or ELF from the share; the host ACL still governs opening the file.
	if fi.Mode().IsRegular() {
		a.Mode |= (a.Mode & 0444) >> 2
	}
	st := fi.Sys().(*syscall.Win32FileAttributeData)
	t := time.Unix(0, st.LastAccessTime.Nanoseconds())
	a.ATimeSeconds, a.ATimeNanoSeconds = uint64(t.Unix()), uint64(t.Nanosecond())
	valid.ATime = true
}

func (n *node) StatFS() (p9.FSStat, error) {
	dir, err := windows.UTF16PtrFromString(n.s.Root.Name())
	if err != nil {
		return p9.FSStat{}, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(dir, &avail, &total, &free); err != nil {
		return p9.FSStat{}, err
	}
	const block = 4096
	return p9.FSStat{BlockSize: block, Blocks: total / block, BlocksFree: free / block, BlocksAvailable: avail / block, NameLength: 255}, nil
}
