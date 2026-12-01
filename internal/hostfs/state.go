package hostfs

import (
	"io/fs"
	"math"
	"os"
	"sync"
	"time"

	"github.com/hugelgupf/p9/linux"
	"github.com/hugelgupf/p9/p9"
)

// State holds what the shares of one guest know beyond the host files: the
// guest's byte-range locks and the FIFOs and Unix sockets it created. Every
// share of a guest uses the same State, so a file reached through the home
// and through a drive has one set of locks.
type State struct {
	mu       sync.Mutex
	released chan struct{} // closed when any lock is released
	locks    map[uint64][]lock
	specials map[uint64]special
}

func NewState() *State {
	return &State{released: make(chan struct{}), locks: map[uint64][]lock{}, specials: map[uint64]special{}}
}

// lockOwner is a guest process, as the Linux client names it.
type lockOwner struct {
	client string
	pid    int
}

type lock struct {
	owner lockOwner
	// The file the guest opened. Its final close releases what remains,
	// such as a flock lock that a forked child closes last.
	opened     *node
	write      bool
	start, end uint64 // end is exclusive
}

func (l lock) overlaps(start, end uint64) bool { return l.start < end && start < l.end }

// blockedLockWait bounds how long one blocking request waits on the host.
// The guest then sleeps for its lock timeout and asks again. A short wait
// keeps an interrupted process from waiting on its own request.
const blockedLockWait = 500 * time.Millisecond

// Lock implements POSIX record locks for the guest. Linux sends flock
// requests as whole-file record locks. The host's own locks are not
// involved: guest locks coordinate guest processes only.
func (n *node) Lock(pid int, typ p9.LockType, flags p9.LockFlags, start, length uint64, client string) (p9.LockStatus, error) {
	st := n.s.State
	if st == nil || n.file == nil {
		return p9.LockStatusError, linux.ENOLCK
	}
	qid, _, err := n.info()
	if err != nil {
		return p9.LockStatusError, err
	}
	id := qid.Path
	end := uint64(math.MaxUint64)
	if length != 0 && start <= math.MaxUint64-length {
		end = start + length
	}
	req := lock{owner: lockOwner{client, pid}, opened: n, write: typ == p9.WriteLock, start: start, end: end}
	switch typ {
	case p9.Unlock:
		st.unlock(id, req.owner, start, end)
		return p9.LockStatusOK, nil
	case p9.ReadLock, p9.WriteLock:
	default:
		return p9.LockStatusError, linux.EINVAL
	}
	deadline := time.NewTimer(blockedLockWait)
	defer deadline.Stop()
	for {
		released, ok := st.tryLock(id, req)
		if ok {
			n.locked.Store(true)
			return p9.LockStatusOK, nil
		}
		if flags&p9.LockFlagsBlock == 0 {
			return p9.LockStatusBlocked, nil
		}
		select {
		case <-released:
		case <-deadline.C:
			return p9.LockStatusBlocked, nil
		}
	}
}

// tryLock takes req unless another owner holds a conflicting lock. It
// returns a channel that closes when a lock is next released.
func (s *State) tryLock(id uint64, req lock) (<-chan struct{}, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.locks[id] {
		if l.owner != req.owner && l.overlaps(req.start, req.end) && (l.write || req.write) {
			return s.released, false
		}
	}
	// The new lock replaces whatever the owner held in its range, which
	// can convert a read lock to a write lock or the reverse.
	s.locks[id] = append(s.remove(id, req.owner, req.start, req.end), req)
	return nil, true
}

func (s *State) unlock(id uint64, owner lockOwner, start, end uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set(id, s.remove(id, owner, start, end))
	s.wake()
}

// remove returns the file's locks without owner's coverage of [start, end).
func (s *State) remove(id uint64, owner lockOwner, start, end uint64) []lock {
	var kept []lock
	for _, l := range s.locks[id] {
		if l.owner != owner || !l.overlaps(start, end) {
			kept = append(kept, l)
			continue
		}
		if l.start < start {
			left := l
			left.end = start
			kept = append(kept, left)
		}
		if end < l.end {
			right := l
			right.start = end
			kept = append(kept, right)
		}
	}
	return kept
}

func (s *State) set(id uint64, locks []lock) {
	if len(locks) == 0 {
		delete(s.locks, id)
	} else {
		s.locks[id] = locks
	}
}

func (s *State) wake() {
	close(s.released)
	s.released = make(chan struct{})
}

// closed releases the locks taken through an open file when the guest
// closes it.
func (s *State) closed(n *node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, locks := range s.locks {
		var kept []lock
		for _, l := range locks {
			if l.opened != n {
				kept = append(kept, l)
			}
		}
		s.set(id, kept)
	}
	s.wake()
}

// A special file is an empty host file that the guest sees as a FIFO or
// socket. The pipe or socket itself lives in the guest kernel, so the host
// file only holds its name while the guest runs.
type special struct {
	typ   p9.FileMode
	mtime time.Time
	root  *os.Root
	path  string
}

func (s *State) addSpecial(id uint64, sp special) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.specials[id] = sp
}

// mode reports the guest's type for a host file.
func (s *State) mode(id uint64, fi fs.FileInfo) p9.FileMode {
	mode := p9.ModeFromOS(fi.Mode())
	if s == nil || !fi.Mode().IsRegular() || fi.Size() != 0 {
		return mode
	}
	s.mu.Lock()
	sp, ok := s.specials[id]
	s.mu.Unlock()
	// A host file that reuses a deleted placeholder's ID has another time.
	if ok && fi.ModTime().Equal(sp.mtime) {
		return sp.typ | mode.Permissions()
	}
	return mode
}

func (s *State) forget(id uint64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.specials, id)
}

func (s *State) moved(id uint64, root *os.Root, path string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sp, ok := s.specials[id]; ok {
		sp.root, sp.path = root, path
		s.specials[id] = sp
	}
}

// Close removes the host files that stood for FIFOs and sockets. Call it
// after the guest has stopped and before closing the mount roots.
func (s *State) Close() {
	s.mu.Lock()
	specials := s.specials
	s.specials = map[uint64]special{}
	s.mu.Unlock()
	for id, sp := range specials {
		n := &node{s: &Share{Mount: Mount{Root: sp.root}}, path: sp.path}
		got, fi, err := n.info()
		if err != nil || got.Path != id || !fi.Mode().IsRegular() || fi.Size() != 0 || !fi.ModTime().Equal(sp.mtime) {
			continue
		}
		sp.root.Remove(sp.path)
	}
}
