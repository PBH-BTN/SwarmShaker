package protocol

import (
	"encoding/binary"
	"net/netip"

	"github.com/anacrolix/torrent/bencode"
)

const (
	FlagUTP       byte = 4
	FlagHolepunch byte = 8
)

type Peer struct {
	Addr  netip.AddrPort
	Flags byte
}

type PEX struct {
	Added   []Peer
	Dropped []netip.AddrPort
}

type compactPEX struct {
	Added    []byte `bencode:"added,omitempty"`
	Flags    []byte `bencode:"added.f,omitempty"`
	Added6   []byte `bencode:"added6,omitempty"`
	Flags6   []byte `bencode:"added6.f,omitempty"`
	Dropped  []byte `bencode:"dropped,omitempty"`
	Dropped6 []byte `bencode:"dropped6,omitempty"`
}

func AppendCompact(dst []byte, ap netip.AddrPort) []byte {
	dst = append(dst, ap.Addr().AsSlice()...)
	return binary.BigEndian.AppendUint16(dst, ap.Port())
}

func (p PEX) Encode() ([]byte, error) {
	if len(p.Added) > 50 || len(p.Dropped) > 50 {
		return nil, ErrTooLarge
	}
	var c compactPEX
	for _, p := range p.Added {
		if !p.Addr.IsValid() || p.Addr.Port() == 0 || p.Addr.Addr().Is4In6() {
			return nil, ErrInvalid
		}
		if p.Addr.Addr().Is4() {
			c.Added = AppendCompact(c.Added, p.Addr)
			c.Flags = append(c.Flags, p.Flags)
		} else {
			c.Added6 = AppendCompact(c.Added6, p.Addr)
			c.Flags6 = append(c.Flags6, p.Flags)
		}
	}
	for _, a := range p.Dropped {
		if !a.IsValid() || a.Port() == 0 || a.Addr().Is4In6() {
			return nil, ErrInvalid
		}
		if a.Addr().Is4() {
			c.Dropped = AppendCompact(c.Dropped, a)
		} else {
			c.Dropped6 = AppendCompact(c.Dropped6, a)
		}
	}
	return bencode.Marshal(c)
}

func CompactPeers(data, flags []byte, ipv6 bool, maxPeers int) ([]Peer, error) {
	size := 6
	if ipv6 {
		size = 18
	}
	if len(data)%size != 0 || flags != nil && len(flags) != len(data)/size {
		return nil, ErrInvalid
	}
	out := make([]Peer, min(maxPeers, len(data)/size))
	for i := range out {
		ip, _ := netip.AddrFromSlice(data[:size-2])
		if ip.Is4In6() {
			return nil, ErrInvalid
		}
		out[i].Addr = netip.AddrPortFrom(ip, binary.BigEndian.Uint16(data[size-2:]))
		if flags != nil {
			out[i].Flags = flags[i]
		}
		data = data[size:]
	}
	return out, nil
}

func DecodePEX(b []byte, maxAdded, maxDropped int) (PEX, error) {
	var c compactPEX
	var p PEX
	if err := DecodeDictionary(b, &c); err != nil {
		return p, err
	}
	if len(c.Added)/6+len(c.Added6)/18 > min(50, maxAdded) || len(c.Dropped)/6+len(c.Dropped6)/18 > min(50, maxDropped) {
		return p, ErrTooLarge
	}
	for _, x := range []struct {
		data, flags []byte
		v6, drop    bool
	}{
		{c.Added, c.Flags, false, false}, {c.Added6, c.Flags6, true, false}, {c.Dropped, nil, false, true}, {c.Dropped6, nil, true, true},
	} {
		peers, err := CompactPeers(x.data, x.flags, x.v6, 50)
		if err != nil {
			return p, err
		}
		for _, peer := range peers {
			if x.drop {
				p.Dropped = append(p.Dropped, peer.Addr)
			} else {
				p.Added = append(p.Added, peer)
			}
		}
	}
	return p, nil
}
