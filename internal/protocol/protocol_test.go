package protocol

import (
	"bytes"
	"errors"
	"net/netip"
	"reflect"
	"testing"
)

func TestHandshake(t *testing.T) {
	id, e := NewPeerID("-SWSHAKR-")
	if e != nil || string(id[:9]) != "-SWSHAKR-" {
		t.Fatal(id, e)
	}
	var b bytes.Buffer
	h := Hash{1, 2, 255}
	if err := WriteHandshake(&b, h, id, true); err != nil {
		t.Fatal(err)
	}
	got, e := ReadHandshake(&b)
	if e != nil || got != (Handshake{h, id, true, true}) {
		t.Fatal(got, e)
	}
	hello, e := Hello("client", 51413, netip.MustParseAddr("::ffff:1.2.3.4"), true, true)
	if e != nil || bytes.Contains(hello, []byte("metadata")) || !bytes.Contains(hello, []byte("4:reqqi0e")) {
		t.Fatal(string(hello), e)
	}
	f, e := ReadFrame(bytes.NewReader(Extension(0, hello)), 1024)
	if e != nil || f.ID != Extended || f.Extension != 0 {
		t.Fatal(f, e)
	}
	ext, e := DecodeHello(f.Payload)
	if e != nil ||
		ext.Port != 51413 ||
		len(ext.Map) != 2 ||
		ext.Map["ut_pex"] != 1 ||
		ext.Map["ut_holepunch"] != 2 ||
		!bytes.Equal(ext.YourIP, []byte{1, 2, 3, 4}) {
		t.Fatal(ext, e)
	}
}

func TestSignaling(t *testing.T) {
	v4 := netip.MustParseAddrPort("1.2.3.4:4000")
	v6 := netip.MustParseAddrPort("[2606:4700::1]:5000")
	p := PEX{[]Peer{{v4, 12}, {v6, 8}}, []netip.AddrPort{v4, v6}}
	data, e := p.Encode()
	if e != nil {
		t.Fatal(e)
	}
	if q, e := DecodePEX(data, 2, 2); e != nil || !reflect.DeepEqual(q, p) {
		t.Fatal(q, e)
	}
	if _, e := DecodePEX(data, 1, 2); !errors.Is(e, ErrTooLarge) {
		t.Fatal(e)
	}
	for _, h := range []Holepunch{{Rendezvous, v4, 0}, {Connect, v6, 0}, {Error, v6, NoSupport}, {Error, v4, NoSelf}} {
		b, e := h.Encode()
		if e != nil {
			t.Fatal(e)
		}
		if q, e := DecodeHolepunch(b); e != nil || q != h {
			t.Fatal(q, e)
		}
		if _, e := DecodeHolepunch(b[:len(b)-1]); e == nil {
			t.Fatal("accepted truncated message")
		}
	}
}

func TestMalformedAndDiscard(t *testing.T) {
	for _, b := range [][]byte{{0, 0, 0, 1, 20}, {255, 255, 255, 255}, {0, 0, 0, 3, 20, 1}} {
		if _, e := ReadFrame(bytes.NewReader(b), 1024); e == nil {
			t.Fatal(b)
		}
	}
	for _, b := range []string{"d5:added1:ae", "d5:added999999999:a", "degarbage", "d7:added.f1:ae"} {
		if _, e := DecodePEX([]byte(b), 50, 50); e == nil {
			t.Fatal(b)
		}
	}
	if _, e := ReadHandshake(bytes.NewReader([]byte{18})); e == nil {
		t.Fatal("bad protocol")
	}
	r := bytes.NewReader([]byte{0, 0, 0, 3, Piece, 1, 2, 0, 0, 0, 0})
	f, e := ReadFrame(r, 16)
	if e != nil || f.ID != Piece || f.Payload != nil {
		t.Fatal(f, e)
	}
	if f, e = ReadFrame(r, 16); e != nil || !f.Keepalive {
		t.Fatal(f, e)
	}
}
