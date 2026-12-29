package protocol

import (
	"encoding/binary"
	"net/netip"
)

const (
	Rendezvous byte = iota
	Connect
	Error
)
const (
	NoSuchPeer uint32 = iota + 1
	NotConnected
	NoSupport
	NoSelf
)

type Holepunch struct {
	Type   byte
	Target netip.AddrPort
	Code   uint32
}

func (h Holepunch) Encode() ([]byte, error) {
	if !h.Target.IsValid() || h.Type > Error || h.Target.Addr().Zone() != "" {
		return nil, ErrInvalid
	}
	b := []byte{h.Type, 0}
	if h.Target.Addr().Is6() {
		b[1] = 1
	}
	b = AppendCompact(b, h.Target)
	if h.Type == Error {
		b = binary.BigEndian.AppendUint32(b, h.Code)
	}
	return b, nil
}

func DecodeHolepunch(b []byte) (Holepunch, error) {
	var h Holepunch
	if len(b) < 8 || b[0] > Error || b[1] > 1 {
		return h, ErrInvalid
	}
	h.Type = b[0]
	n := 8 + 12*int(b[1])
	if h.Type == Error {
		n += 4
	}
	if len(b) != n {
		return h, ErrInvalid
	}
	if h.Type == Error {
		n -= 4
		h.Code = binary.BigEndian.Uint32(b[n:])
	}
	ip, _ := netip.AddrFromSlice(b[2 : n-2])
	if ip.Is4In6() {
		return h, ErrInvalid
	}
	h.Target = netip.AddrPortFrom(ip, binary.BigEndian.Uint16(b[n-2:n]))
	return h, nil
}
