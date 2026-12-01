package hostfs

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"sync"

	"github.com/hugelgupf/p9/p9"
)

// Serve answers the guest's 9P requests on c until it closes.
func (s *Share) Serve(c io.ReadWriteCloser) error {
	w := &frameWriter{w: c}
	r := &getlockFilter{r: bufio.NewReaderSize(c, 64<<10), w: w}
	return p9.NewServer(s).Handle(struct {
		io.Reader
		io.Closer
	}{r, c}, struct {
		io.Writer
		io.Closer
	}{w, c})
}

// 9P2000.L message types and the F_UNLCK lock type.
const (
	tgetlock     = 54
	rgetlock     = 55
	unlockedType = 2
	headerSize   = 7 // size[4] type[1] tag[2]
)

// getlockFilter answers Tgetlock, which the p9 server does not know, and
// passes every other message through. Linux asks the server only after it
// found no conflicting lock among the guest's own processes. A lock exists
// only while a process has the file open, which keeps the guest's inode and
// its lock list shared, so the answer is always that the range is free.
type getlockFilter struct {
	r    *bufio.Reader
	w    *frameWriter
	left uint32 // bytes of the current message not yet passed through
}

func (g *getlockFilter) Read(p []byte) (int, error) {
	for g.left == 0 {
		hdr, err := g.r.Peek(headerSize)
		if err != nil {
			if len(hdr) > 0 && errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
		size := binary.LittleEndian.Uint32(hdr)
		if hdr[4] != tgetlock || size < headerSize || size > 1<<16 {
			// The server rejects a malformed message itself.
			g.left = max(size, 1)
			break
		}
		msg := make([]byte, size)
		if _, err := io.ReadFull(g.r, msg); err != nil {
			return 0, err
		}
		if err := g.answer(msg); err != nil {
			return 0, err
		}
	}
	n, err := g.r.Read(p[:min(uint32(len(p)), g.left)])
	g.left -= uint32(n)
	return n, err
}

// answer replies to Tgetlock: tag[2] fid[4] type[1] start[8] length[8]
// proc_id[4] client_id[s]. Rgetlock repeats the range, process and client
// with type F_UNLCK.
func (g *getlockFilter) answer(msg []byte) error {
	tag, body := msg[5:7], msg[headerSize:]
	const fixed = 4 + 1 + 8 + 8 + 4
	if len(body) < fixed+2 {
		return errors.New("short 9P getlock request")
	}
	rest := body[4+1:] // start, length, proc_id, client_id
	reply := make([]byte, 0, headerSize+1+len(rest))
	reply = binary.LittleEndian.AppendUint32(reply, uint32(headerSize+1+len(rest)))
	reply = append(reply, rgetlock)
	reply = append(reply, tag...)
	reply = append(reply, unlockedType)
	reply = append(reply, rest...)
	return g.w.writeFrame(reply)
}

// frameWriter keeps the server's messages whole: the server writes each one
// as several consecutive writes, and a getlock reply must not land between
// them.
type frameWriter struct {
	mu   sync.Mutex // held from a message's first byte to its last
	w    io.Writer
	left uint32
}

func (f *frameWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		if f.left == 0 {
			if len(p) < 4 {
				return n, errors.New("9P message size split across writes")
			}
			f.mu.Lock()
			f.left = binary.LittleEndian.Uint32(p)
		}
		m, err := f.w.Write(p[:min(uint32(len(p)), f.left)])
		n += m
		f.left -= uint32(m)
		p = p[m:]
		if f.left == 0 || err != nil {
			f.left = 0
			f.mu.Unlock()
		}
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

func (f *frameWriter) writeFrame(msg []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, err := f.w.Write(msg)
	return err
}
