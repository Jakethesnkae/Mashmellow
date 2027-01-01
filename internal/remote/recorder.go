package remote

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
)

const (
	recordingMax = 20 << 20
	recordingBuf = 32 << 10
)

// recorder saves terminal output, never input, as encrypted chunks of events.
// An event is: milliseconds since start (4 bytes), length (4 bytes), bytes.
type recorder struct {
	f     *os.File
	id    string
	key   []byte
	start time.Time
	buf   []byte
	n     int
	size  int
}

func newRecorder(path, id string, key []byte) (*recorder, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &recorder{f: f, id: id, key: key, start: time.Now()}, nil
}

func (r *recorder) write(b []byte) {
	if r == nil || r.size > recordingMax {
		return
	}
	r.size += len(b)
	r.buf = binary.BigEndian.AppendUint32(r.buf, uint32(time.Since(r.start).Milliseconds()))
	r.buf = binary.BigEndian.AppendUint32(r.buf, uint32(len(b)))
	r.buf = append(r.buf, b...)
	if len(r.buf) > recordingBuf {
		r.flush()
	}
}

func (r *recorder) flush() {
	if len(r.buf) == 0 {
		return
	}
	c := crypt.Seal(r.key, fmt.Sprintf("rec:%s:%d", r.id, r.n), r.buf)
	r.n++
	r.buf = r.buf[:0]
	if _, err := r.f.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(c))), c...)); err != nil {
		r.size = recordingMax + 1 // disk trouble ends the recording, not the terminal
	}
}

func (r *recorder) finish() {
	if r != nil {
		r.flush()
		r.f.Close()
	}
}

func (r *recorder) discard() {
	if r != nil {
		r.f.Close()
		os.Remove(r.f.Name())
	}
}

type Event struct {
	At   uint32 `json:"at"`
	Data string `json:"data"`
}

func (m *Manager) Recording(id *crypt.Ident, rid string) ([]Event, error) {
	items, err := m.Store.Local(id)
	if err != nil {
		return nil, err
	}
	if items[rid].Kind != "log" {
		return nil, fault.New(404, "That recording does not exist.")
	}
	key := id.LocalKey()
	f, err := os.Open(m.Store.RecordingPath(rid))
	if err != nil {
		return nil, fault.New(404, "That session was not recorded.")
	}
	defer f.Close()
	out := []Event{}
	for n := 0; ; n++ {
		var size uint32
		if err := binary.Read(f, binary.BigEndian, &size); err == io.EOF {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		if size > recordingMax {
			return nil, fault.New(500, "The recording is damaged.")
		}
		c := make([]byte, size)
		if _, err := io.ReadFull(f, c); err != nil {
			return out, nil // cut short by a crash, keep what is there
		}
		b, err := crypt.Open(key, fmt.Sprintf("rec:%s:%d", rid, n), c)
		if err != nil {
			return nil, fault.New(500, "The recording is damaged.")
		}
		for len(b) >= 8 {
			at, l := binary.BigEndian.Uint32(b), int(binary.BigEndian.Uint32(b[4:]))
			if len(b) < 8+l {
				break
			}
			out = append(out, Event{at, base64.StdEncoding.EncodeToString(b[8 : 8+l])})
			b = b[8+l:]
		}
	}
}
