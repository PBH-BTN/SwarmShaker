package protocol

import (
	"bytes"
	"net/netip"

	"github.com/anacrolix/torrent/bencode"
)

const (
	PEXID       byte = 1
	HolepunchID byte = 2
)

type Extensions struct {
	Map    map[string]byte `bencode:"m"`
	Client string          `bencode:"v"`
	Port   uint16          `bencode:"p"`
	YourIP []byte          `bencode:"yourip"`
	Queue  int             `bencode:"reqq"`
}

func Hello(client string, port int, source netip.Addr, pex, hp bool) ([]byte, error) {
	m := map[string]byte{}
	if pex {
		m["ut_pex"] = PEXID
	}
	if hp {
		m["ut_holepunch"] = HolepunchID
	}
	return bencode.Marshal(Extensions{Map: m, Client: client, Port: uint16(port), YourIP: source.Unmap().AsSlice()})
}

func DecodeDictionary(data []byte, dst any) error {
	if len(data) < 2 || data[0] != 'd' {
		return ErrInvalid
	}
	d := bencode.NewDecoder(bytes.NewReader(data))
	d.MaxStrLen = int64(len(data))
	if err := d.Decode(dst); err != nil {
		return err
	}
	return d.ReadEOF()
}

func DecodeHello(b []byte) (Extensions, error) {
	var e Extensions
	if err := DecodeDictionary(b, &e); err != nil {
		return e, err
	}
	if len(e.Client) > 255 || e.Map["ut_pex"] != 0 && e.Map["ut_pex"] == e.Map["ut_holepunch"] {
		return e, ErrInvalid
	}
	return e, nil
}
