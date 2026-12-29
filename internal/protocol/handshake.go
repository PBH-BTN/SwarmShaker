// Package protocol implements a signaling-only subset of BitTorrent.
package protocol

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"math/big"
)

const protocolName = "BitTorrent protocol"

type Hash [20]byte

func (h Hash) String() string { return hex.EncodeToString(h[:]) }

type PeerID [20]byte

func NewPeerID(prefix string) (PeerID, error) {
	var id PeerID
	if len(prefix) != 9 {
		return id, errors.New("peer id prefix must be nine bytes")
	}
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	copy(id[:], prefix)
	for i := len(prefix); i < len(id); i++ {
		n, e := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if e != nil {
			return id, e
		}
		id[i] = alphabet[n.Int64()]
	}
	return id, nil
}

type Handshake struct {
	Hash          Hash
	ID            PeerID
	Extended, DHT bool
}

var ErrInvalid = errors.New("invalid BitTorrent message")

func ReadHandshake(r io.Reader) (Handshake, error) {
	var b [68]byte
	if _, err := io.ReadFull(r, b[:1]); err != nil {
		return Handshake{}, err
	}
	if b[0] != 19 {
		return Handshake{}, ErrInvalid
	}
	if _, err := io.ReadFull(r, b[1:]); err != nil {
		return Handshake{}, err
	}
	if string(b[1:20]) != protocolName {
		return Handshake{}, ErrInvalid
	}
	return Handshake{Hash: Hash(b[28:48]), ID: PeerID(b[48:]), Extended: b[25]&16 != 0, DHT: b[27]&1 != 0}, nil
}

func WriteHandshake(w io.Writer, h Hash, id PeerID, dht bool) error {
	var b [68]byte
	b[0] = 19
	copy(b[1:], protocolName)
	b[25] = 16
	if dht {
		b[27] = 1
	}
	copy(b[28:], h[:])
	copy(b[48:], id[:])
	_, err := w.Write(b[:])
	return err
}
