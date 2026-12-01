package hostfs

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hugelgupf/p9/linux"
	"github.com/hugelgupf/p9/p9"
)

func testDir(t *testing.T, state *State) (*node, string) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	s := &Share{Mount: Mount{Guest: Mountpoint, Root: root}, State: state}
	s.All = []Mount{s.Mount}
	return &node{s: s, path: "."}, dir
}

func openFile(t *testing.T, dir *node, name string) *node {
	t.Helper()
	_, f, err := dir.Walk([]string{name})
	if err != nil {
		t.Fatal(err)
	}
	n := f.(*node)
	if _, _, err := n.Open(p9.ReadWrite); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	return n
}

func TestRecordLocks(t *testing.T) {
	dir, host := testDir(t, NewState())
	if err := os.WriteFile(filepath.Join(host, "db"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	a, b := openFile(t, dir, "db"), openFile(t, dir, "db")
	check := func(n *node, pid int, typ p9.LockType, flags p9.LockFlags, start, length uint64, want p9.LockStatus) {
		t.Helper()
		got, err := n.Lock(pid, typ, flags, start, length, "guest")
		if err != nil || got != want {
			t.Fatalf("pid %d %v [%d+%d] = %v, %v; want %v", pid, typ, start, length, got, err, want)
		}
	}
	check(a, 1, p9.WriteLock, 0, 0, 10, p9.LockStatusOK)
	check(b, 2, p9.ReadLock, 0, 5, 1, p9.LockStatusBlocked)
	check(b, 2, p9.WriteLock, 0, 10, 0, p9.LockStatusOK) // to the end, after pid 1's range
	check(a, 1, p9.WriteLock, 0, 20, 1, p9.LockStatusBlocked)
	// An owner never conflicts with itself, and a new lock replaces its own.
	check(a, 1, p9.ReadLock, 0, 0, 10, p9.LockStatusOK)
	check(b, 2, p9.ReadLock, 0, 3, 1, p9.LockStatusOK)
	check(b, 2, p9.WriteLock, 0, 3, 1, p9.LockStatusBlocked)
	// Unlocking the middle of a range splits it.
	check(a, 1, p9.Unlock, 0, 3, 2, p9.LockStatusOK)
	check(b, 2, p9.WriteLock, 0, 3, 2, p9.LockStatusOK)
	check(b, 2, p9.WriteLock, 0, 2, 1, p9.LockStatusBlocked)
	check(b, 2, p9.WriteLock, 0, 5, 1, p9.LockStatusBlocked)

	// A blocking request waits for the conflicting lock's release.
	go func() {
		time.Sleep(50 * time.Millisecond)
		a.Lock(1, p9.Unlock, 0, 0, 0, "guest")
	}()
	check(b, 2, p9.WriteLock, p9.LockFlagsBlock, 0, 1, p9.LockStatusOK)
	// Without a release it gives up and lets the guest ask again.
	start := time.Now()
	check(a, 1, p9.ReadLock, p9.LockFlagsBlock, 0, 1, p9.LockStatusBlocked)
	if time.Since(start) < blockedLockWait {
		t.Fatalf("blocking request returned after %v", time.Since(start))
	}
	// Closing the file releases what was locked through it.
	b.Close()
	check(a, 1, p9.WriteLock, 0, 0, 0, p9.LockStatusOK)
}

func TestLocksNeedState(t *testing.T) {
	dir, host := testDir(t, nil)
	if err := os.WriteFile(filepath.Join(host, "f"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openFile(t, dir, "f").Lock(1, p9.WriteLock, 0, 0, 0, "guest"); !errors.Is(err, linux.ENOLCK) {
		t.Fatalf("lock without state: %v", err)
	}
}

func TestSpecialFiles(t *testing.T) {
	state := NewState()
	dir, host := testDir(t, state)
	if _, err := dir.Mknod("pipe", p9.ModeNamedPipe|0640, 0, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := dir.Mknod("sock", p9.ModeSocket|0755, 0, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := dir.Mknod("plain", p9.ModeRegular|0600, 0, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := dir.Mknod("tty", p9.ModeCharacterDevice|0600, 4, 1, 0, 0); !errors.Is(err, linux.EPERM) {
		t.Fatalf("character device: %v", err)
	}
	if err := os.WriteFile(filepath.Join(host, "empty"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	typeOf := func(name string) p9.FileMode {
		t.Helper()
		_, f, err := dir.Walk([]string{name})
		if err != nil {
			t.Fatal(err)
		}
		_, _, attr, err := f.GetAttr(p9.AttrMaskAll)
		if err != nil {
			t.Fatal(err)
		}
		return attr.Mode.FileType()
	}
	for name, want := range map[string]p9.FileMode{"pipe": p9.ModeNamedPipe, "sock": p9.ModeSocket, "plain": p9.ModeRegular, "empty": p9.ModeRegular} {
		if got := typeOf(name); got != want {
			t.Errorf("type of %s = %o, want %o", name, got, want)
		}
	}
	if fi, err := os.Lstat(filepath.Join(host, "pipe")); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("host placeholder: %v, %v", fi, err)
	}
	entries, err := dir.Readdir(0, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name == "pipe" && e.Type != p9.QIDType(p9.ModeNamedPipe>>12) {
			t.Errorf("directory entry type of pipe = %d", e.Type)
		}
	}

	if err := dir.RenameAt("pipe", dir, "renamed"); err != nil {
		t.Fatal(err)
	}
	if got := typeOf("renamed"); got != p9.ModeNamedPipe {
		t.Errorf("renamed FIFO has type %o", got)
	}
	if err := dir.UnlinkAt("sock", 0); err != nil {
		t.Fatal(err)
	}
	// Linux would refuse to make a FIFO without a state, as before.
	bare, _ := testDir(t, nil)
	if _, err := bare.Mknod("pipe", p9.ModeNamedPipe|0600, 0, 0, 0, 0); !errors.Is(err, linux.EPERM) {
		t.Fatalf("FIFO without state: %v", err)
	}

	// When the guest stops, the placeholders go and other files stay.
	state.Close()
	for name, exists := range map[string]bool{"renamed": false, "sock": false, "plain": true, "empty": true} {
		if _, err := os.Lstat(filepath.Join(host, name)); (err == nil) != exists {
			t.Errorf("after close, %s: %v; want exists=%t", name, err, exists)
		}
	}
}

func frame(typ byte, tag uint16, body []byte) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(headerSize+len(body)))
	b = append(b, typ)
	b = binary.LittleEndian.AppendUint16(b, tag)
	return append(b, body...)
}

func TestGetlockAnswer(t *testing.T) {
	// fid, type F_WRLCK, start 4, length 2, proc_id 77, client "mola"
	req := binary.LittleEndian.AppendUint32(nil, 9)
	req = append(req, 1)
	req = binary.LittleEndian.AppendUint64(req, 4)
	req = binary.LittleEndian.AppendUint64(req, 2)
	req = binary.LittleEndian.AppendUint32(req, 77)
	req = binary.LittleEndian.AppendUint16(req, 4)
	req = append(req, "mola"...)
	before, after := frame(100, 0xffff, []byte("version")), frame(110, 3, []byte("walk"))
	stream := append(append(append([]byte{}, before...), frame(tgetlock, 5, req)...), after...)

	var replies bytes.Buffer
	r := &getlockFilter{r: bufio.NewReader(bytes.NewReader(stream)), w: &frameWriter{w: &replies}}
	passed, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if want := append(append([]byte{}, before...), after...); !bytes.Equal(passed, want) {
		t.Fatalf("passed %q, want %q", passed, want)
	}
	want := frame(rgetlock, 5, append([]byte{unlockedType}, req[5:]...))
	if !bytes.Equal(replies.Bytes(), want) {
		t.Fatalf("reply %x, want %x", replies.Bytes(), want)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

func TestFrameWriterKeepsMessagesWhole(t *testing.T) {
	var out lockedBuffer
	w := &frameWriter{w: &out}
	long := frame(117, 1, bytes.Repeat([]byte{'s'}, 64))
	short := frame(rgetlock, 2, []byte("g"))
	// The server writes the header and the payload separately.
	if _, err := w.Write(long[:headerSize]); err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- w.writeFrame(short) }()
	time.Sleep(20 * time.Millisecond)
	if _, err := w.Write(long[headerSize:]); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if want := append(append([]byte{}, long...), short...); !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("stream %q, want %q", out.Bytes(), want)
	}
}
