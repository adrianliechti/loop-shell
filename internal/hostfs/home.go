// Package hostfs serves a live host directory to unkernel's Linux 9P client.
package hostfs

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/hugelgupf/p9/fsimpl/templatefs"
	"github.com/hugelgupf/p9/linux"
	"github.com/hugelgupf/p9/p9"
)

const Mountpoint = "/home/user"

type Home struct{ Root *os.Root }

func (h Home) Attach() (p9.File, error) { return &node{root: h.Root, path: "."}, nil }

type node struct {
	templatefs.NoopFile
	root       *os.Root
	path       string
	file       *os.File
	appendMode bool
	dirMu      sync.Mutex
	entries    []fs.DirEntry
}

func (n *node) child(name string) (*node, error) {
	// Each 9P name is one Linux component. In particular, a Windows drive
	// or backslash must never acquire a second meaning on the host.
	local, err := filepath.Localize(name)
	if err != nil || name == "." || strings.Contains(name, "/") {
		return nil, linux.EINVAL
	}
	return &node{root: n.root, path: filepath.Join(n.path, local)}, nil
}

func (n *node) Walk(names []string) ([]p9.QID, p9.File, error) {
	cur := &node{root: n.root, path: n.path}
	var ids []p9.QID
	for _, name := range names {
		child, err := cur.child(name)
		if err != nil {
			return nil, nil, err
		}
		id, _, err := child.info()
		if err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		cur = child
	}
	return ids, cur, nil
}

func (n *node) info() (p9.QID, fs.FileInfo, error) {
	var fi fs.FileInfo
	var err error
	if n.file != nil {
		fi, err = n.file.Stat()
	} else {
		fi, err = n.root.Lstat(n.path)
	}
	if err != nil {
		return p9.QID{}, nil, err
	}
	id, err := fileID(n, fi)
	return p9.QID{Path: id, Type: p9.ModeFromOS(fi.Mode()).QIDType()}, fi, err
}

func (n *node) GetAttr(_ p9.AttrMask) (p9.QID, p9.AttrMask, p9.Attr, error) {
	id, fi, err := n.info()
	if err != nil {
		return id, p9.AttrMask{}, p9.Attr{}, err
	}
	t := fi.ModTime()
	attr := p9.Attr{Mode: p9.ModeFromOS(fi.Mode()), UID: 1000, GID: 1000, NLink: 1,
		Size: uint64(fi.Size()), BlockSize: 4096, Blocks: uint64(fi.Size()+511) / 512,
		MTimeSeconds: uint64(t.Unix()), MTimeNanoSeconds: uint64(t.Nanosecond()),
		CTimeSeconds: uint64(t.Unix()), CTimeNanoSeconds: uint64(t.Nanosecond())}
	valid := p9.AttrMask{Mode: true, UID: true, GID: true, NLink: true, INo: true, Size: true, Blocks: true, MTime: true, CTime: true}
	hostAttributes(fi, &attr, &valid)
	return id, valid, attr, nil
}

func (n *node) open(mode p9.OpenFlags, flags int, perm fs.FileMode) (p9.QID, uint32, error) {
	// 9P carries Linux open flags on all hosts.
	const linuxTruncate, linuxAppend = 01000, 02000
	flags |= mode.OSFlags()
	if mode&linuxTruncate != 0 {
		flags |= os.O_TRUNC
	}
	if mode&linuxAppend != 0 {
		flags |= os.O_APPEND
		n.appendMode = true
	}
	f, err := n.root.OpenFile(n.path, flags, perm)
	if err != nil {
		return p9.QID{}, 0, err
	}
	n.file = f
	id, _, err := n.info()
	if err != nil {
		f.Close()
		n.file = nil
	}
	return id, 0, err
}

func (n *node) Open(mode p9.OpenFlags) (p9.QID, uint32, error) {
	fi, err := n.root.Lstat(n.path)
	if err != nil {
		return p9.QID{}, 0, err
	}
	if !fi.Mode().IsRegular() && !fi.IsDir() {
		return p9.QID{}, 0, linux.EOPNOTSUPP
	}
	return n.open(mode, 0, 0)
}

func (n *node) Create(name string, mode p9.OpenFlags, perm p9.FileMode, _ p9.UID, _ p9.GID) (p9.File, p9.QID, uint32, error) {
	c, err := n.child(name)
	if err != nil {
		return nil, p9.QID{}, 0, err
	}
	id, unit, err := c.open(mode, os.O_CREATE|os.O_EXCL, perm.OSMode().Perm())
	return c, id, unit, err
}

func (n *node) Close() error {
	if n.file == nil {
		return nil
	}
	return n.file.Close()
}

func (n *node) FSync() error                            { return n.file.Sync() }
func (n *node) ReadAt(p []byte, off int64) (int, error) { return n.file.ReadAt(p, off) }
func (n *node) WriteAt(p []byte, off int64) (int, error) {
	if n.appendMode {
		return n.file.Write(p)
	}
	return n.file.WriteAt(p, off)
}

func (n *node) Mkdir(name string, perm p9.FileMode, _ p9.UID, _ p9.GID) (p9.QID, error) {
	c, err := n.child(name)
	if err != nil {
		return p9.QID{}, err
	}
	if err := n.root.Mkdir(c.path, perm.OSMode().Perm()); err != nil {
		return p9.QID{}, err
	}
	id, _, err := c.info()
	return id, err
}

func (n *node) Readdir(offset uint64, count uint32) (p9.Dirents, error) {
	n.dirMu.Lock()
	defer n.dirMu.Unlock()
	if offset == 0 || n.entries == nil {
		var err error
		n.entries, err = fs.ReadDir(n.root.FS(), filepath.ToSlash(n.path))
		if err != nil {
			return nil, err
		}
	}
	var out p9.Dirents
	for offset < uint64(len(n.entries))+2 {
		// Linux expects the server to include . and .. in a 9P directory.
		var name string
		var c *node
		switch offset {
		case 0:
			name, c = ".", n
		case 1:
			name, c = "..", &node{root: n.root, path: filepath.Dir(n.path)}
		default:
			name = n.entries[offset-2].Name()
			var err error
			c, err = n.child(name)
			if err != nil {
				offset++
				continue
			}
		}
		id, fi, err := c.info()
		if err != nil {
			// Reading a directory can succeed even when an individual
			// entry's metadata is inaccessible. Skip it before sizing the
			// reply so its name cannot block the next page.
			if errors.Is(err, fs.ErrNotExist) || (offset != 0 && isAccessDenied(err)) {
				offset++
				continue
			}
			return nil, err
		}
		size := uint32(24 + len(name)) // encoded 9P2000.L dirent
		if size > count {
			break
		}
		offset++
		out = append(out, p9.Dirent{QID: id, Type: p9.QIDType(p9.ModeFromOS(fi.Mode()) >> 12 & 15), Offset: offset, Name: name})
		count -= size
	}
	return out, nil
}

func (n *node) Symlink(target, name string, _ p9.UID, _ p9.GID) (p9.QID, error) {
	c, err := n.child(name)
	if err != nil {
		return p9.QID{}, err
	}
	// Translate an absolute link into the share so host applications can
	// follow it too. Relative links already work in both namespaces.
	hostTarget := filepath.FromSlash(target)
	clean := path.Clean(target)
	if clean == Mountpoint {
		hostTarget = n.root.Name()
	} else if rel, ok := strings.CutPrefix(clean, Mountpoint+"/"); ok {
		local, err := filepath.Localize(rel)
		if err != nil {
			return p9.QID{}, linux.EINVAL
		}
		hostTarget = filepath.Join(n.root.Name(), local)
	}
	if runtime.GOOS == "windows" && (clean == Mountpoint || strings.HasPrefix(clean, Mountpoint+"/")) {
		// A relative NTFS link works for both files and directories when
		// created through os.Root.Symlink.
		hostTarget, err = filepath.Rel(filepath.Join(n.root.Name(), filepath.Dir(c.path)), hostTarget)
		if err != nil {
			return p9.QID{}, err
		}
	}
	if err := n.root.Symlink(hostTarget, c.path); err != nil {
		return p9.QID{}, err
	}
	id, _, err := c.info()
	return id, err
}

func (n *node) Readlink() (string, error) {
	target, err := n.root.Readlink(n.path)
	if filepath.IsAbs(target) {
		rel, err := filepath.Rel(n.root.Name(), target)
		if err == nil && filepath.IsLocal(rel) {
			return path.Join(Mountpoint, filepath.ToSlash(rel)), nil
		}
	}
	return filepath.ToSlash(target), err
}
func (n *node) Link(target p9.File, name string) error {
	c, err := n.child(name)
	if err != nil {
		return err
	}
	return n.root.Link(target.(*node).path, c.path)
}
func (n *node) RenameAt(old string, dir p9.File, name string) error {
	from, err := n.child(old)
	if err != nil {
		return err
	}
	to, err := dir.(*node).child(name)
	if err != nil {
		return err
	}
	return n.root.Rename(from.path, to.path)
}
func (n *node) Renamed(parent p9.File, name string) {
	n.path = filepath.Join(parent.(*node).path, name)
}
func (n *node) UnlinkAt(name string, flags uint32) error {
	c, err := n.child(name)
	if err != nil {
		return err
	}
	fi, err := n.root.Lstat(c.path)
	if err != nil {
		return err
	}
	if fi.IsDir() && flags&0x200 == 0 {
		return linux.EISDIR
	}
	if !fi.IsDir() && flags&0x200 != 0 {
		return linux.ENOTDIR
	}
	return n.root.Remove(c.path)
}

func (n *node) SetAttr(mask p9.SetAttrMask, a p9.SetAttr) error {
	if mask.UID && a.UID != 1000 || mask.GID && a.GID != 1000 {
		return linux.EPERM
	}
	if mask.Size {
		f := n.file
		if f == nil {
			var err error
			f, err = n.root.OpenFile(n.path, os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer f.Close()
		}
		if err := f.Truncate(int64(a.Size)); err != nil {
			return err
		}
	}
	if mask.Permissions {
		if err := n.root.Chmod(n.path, a.Permissions.OSMode().Perm()); err != nil {
			return err
		}
	}
	if mask.MTime || mask.ATime {
		var at, mt time.Time // zero leaves that timestamp unchanged
		if mask.MTime {
			mt = time.Now()
			if mask.MTimeNotSystemTime {
				mt = time.Unix(int64(a.MTimeSeconds), int64(a.MTimeNanoSeconds))
			}
		}
		if mask.ATime {
			at = time.Now()
			if mask.ATimeNotSystemTime {
				at = time.Unix(int64(a.ATimeSeconds), int64(a.ATimeNanoSeconds))
			}
		}
		return n.root.Chtimes(n.path, at, mt)
	}
	return nil
}
