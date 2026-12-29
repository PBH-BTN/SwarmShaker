package transport

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestSplit(t *testing.T) {
	sock, e := net.ListenPacket("udp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	u, d := split(sock)
	defer u.Close()
	defer d.Close()
	src, e := net.Dial("udp4", sock.LocalAddr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer src.Close()
	hello := append([]byte{0x41}, make([]byte, 19)...)
	for _, b := range [][]byte{nil, {0xff}, []byte("de"), hello} {
		if _, e = src.Write(b); e != nil {
			t.Fatal(e)
		}
	}
	for pc, want := range map[net.PacketConn][]byte{u: hello, d: []byte("de")} {
		pc.SetReadDeadline(time.Now().Add(time.Second))
		b := make([]byte, 32)
		n, _, e := pc.ReadFrom(b)
		if e != nil || !bytes.Equal(b[:n], want) {
			t.Fatal(b, e)
		}
	}
}
