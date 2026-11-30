//go:build unix

package hostfs

import (
	"errors"
	"io/fs"
	"syscall"

	"github.com/hugelgupf/p9/p9"
	"golang.org/x/sys/unix"
)

func isAccessDenied(err error) bool { return errors.Is(err, fs.ErrPermission) }

func fileID(_ *node, fi fs.FileInfo) (uint64, error) {
	st := fi.Sys().(*syscall.Stat_t)
	return st.Ino ^ uint64(st.Dev)*0x9e3779b97f4a7c15, nil
}

func hostAttributes(fi fs.FileInfo, a *p9.Attr, _ *p9.AttrMask) {
	st := fi.Sys().(*syscall.Stat_t)
	a.NLink = p9.NLink(st.Nlink)
	a.BlockSize = uint64(st.Blksize)
	a.Blocks = uint64(st.Blocks)
}

func (n *node) StatFS() (p9.FSStat, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(n.s.Root.Name(), &st); err != nil {
		return p9.FSStat{}, err
	}
	return p9.FSStat{Type: uint32(st.Type), BlockSize: uint32(st.Bsize), Blocks: st.Blocks,
		BlocksFree: st.Bfree, BlocksAvailable: uint64(st.Bavail), Files: st.Files, FilesFree: st.Ffree, NameLength: 255}, nil
}
