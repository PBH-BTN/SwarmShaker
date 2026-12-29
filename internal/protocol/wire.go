package protocol

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	Request  byte = 6
	Piece    byte = 7
	Extended byte = 20
)

var ErrTooLarge = errors.New("message exceeds configured limit")

type Frame struct {
	ID, Extension byte
	Payload       []byte
	Keepalive     bool
}

// ReadFrame discards all non-extension bodies without allocating a piece buffer.
func ReadFrame(r io.Reader, limit int) (Frame, error) {
	var head [4]byte
	var f Frame
	if _, e := io.ReadFull(r, head[:]); e != nil {
		return f, e
	}
	n := binary.BigEndian.Uint32(head[:])
	if n == 0 {
		f.Keepalive = true
		return f, nil
	}
	if uint64(n) > uint64(limit) {
		return f, ErrTooLarge
	}
	if _, e := io.ReadFull(r, head[:1]); e != nil {
		return f, e
	}
	f.ID = head[0]
	if f.ID != Extended {
		_, e := io.CopyN(io.Discard, r, int64(n)-1)
		return f, e
	}
	if n < 2 {
		return f, ErrInvalid
	}
	if _, e := io.ReadFull(r, head[:1]); e != nil {
		return f, e
	}
	f.Extension = head[0]
	f.Payload = make([]byte, n-2)
	_, err := io.ReadFull(r, f.Payload)
	return f, err
}

// Extension and Keepalive are the only available post-handshake encoders.
func Extension(id byte, payload []byte) []byte {
	b := make([]byte, 6+len(payload))
	binary.BigEndian.PutUint32(b, uint32(len(payload)+2))
	b[4], b[5] = Extended, id
	copy(b[6:], payload)
	return b
}

func Keepalive() []byte { return []byte{0, 0, 0, 0} }
