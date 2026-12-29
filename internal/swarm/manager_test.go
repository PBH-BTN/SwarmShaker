package swarm

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/utp"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
	"github.com/PBH-BTN/SwarmShaker/internal/metrics"
	"github.com/PBH-BTN/SwarmShaker/internal/protocol"
	"github.com/PBH-BTN/SwarmShaker/internal/transport"
)

func local(t *testing.T) *Manager {
	t.Helper()
	cfg := config.Defaults()
	cfg.Server.ListenAddr = "127.0.0.1"
	cfg.Server.Port = 0
	cfg.Server.PublicPort = 51413
	cfg.Discovery.DHT.BootstrapNodes = nil // Exercise shared UDP without public discovery.
	cfg.Discovery.Tracker.Enabled = false
	cfg.AntiAbuse.AllowPrivateCIDRs = []string{"127.0.0.1/32"}
	cfg.Limits.SwarmCreateCooldown = time.Nanosecond
	cfg.Limits.MaxHolepunchPerTargetPerMin = 1
	cfg.Protocol.PEX.Interval = 40 * time.Millisecond
	sockets, err := transport.Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	m, err := New(ctx, cfg, sockets, nil, metrics.New(false))
	if err != nil {
		cancel()
		sockets.Close()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- m.Run() }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("shutdown stalled")
		}
	})
	return m
}

func join(t *testing.T, m *Manager, h protocol.Hash, useUTP, hp bool) net.Conn {
	t.Helper()
	var c net.Conn
	var err error
	if useUTP {
		sock, e := utp.NewSocket("udp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { sock.CloseNow() })
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		c, err = sock.DialContext(ctx, "udp", m.sockets.UTP.Addr().String())
	} else {
		c, err = net.DialTimeout("tcp", m.sockets.TCP.Addr().String(), time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(4 * time.Second))
	if e := protocol.WriteHandshake(c, h, protocol.PeerID{2}, false); e != nil {
		t.Fatal(e)
	}
	got, e := protocol.ReadHandshake(c)
	if e != nil || got.Hash != h || !got.Extended {
		t.Fatal(got, e)
	}
	f, e := protocol.ReadFrame(c, 65536)
	if e != nil || f.ID != 20 || f.Extension != 0 || bytes.Contains(f.Payload, []byte("metadata")) {
		t.Fatal(f, e)
	}
	ext := protocol.Extensions{Map: map[string]byte{"ut_pex": 9}, Client: "mock"}
	if hp {
		ext.Map["ut_holepunch"] = 11
	}
	b, e := bencode.Marshal(ext)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Write(protocol.Extension(0, b)); e != nil {
		t.Fatal(e)
	}
	return c
}

func addr(c net.Conn) netip.AddrPort { return netip.MustParseAddrPort(c.LocalAddr().String()) }
func recv(t *testing.T, c net.Conn, want byte) []byte {
	t.Helper()
	for {
		f, e := protocol.ReadFrame(c, 65536)
		if e != nil || f.ID != 20 {
			t.Fatalf("expected ext %d, got %+v %v", want, f, e)
		}
		if f.Extension == want {
			return f.Payload
		}
		if f.Extension != 9 {
			t.Fatalf("unexpected extension %d", f.Extension)
		}
	}
}

func request(t *testing.T, c net.Conn, dst netip.AddrPort) {
	t.Helper()
	b, e := (protocol.Holepunch{Type: protocol.Rendezvous, Target: dst}).Encode()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Write(protocol.Extension(protocol.HolepunchID, b)); e != nil {
		t.Fatal(e)
	}
}

func expect(t *testing.T, c net.Conn, dst netip.AddrPort, code uint32) {
	t.Helper()
	h, e := protocol.DecodeHolepunch(recv(t, c, 11))
	kind := protocol.Connect
	if code > 0 {
		kind = protocol.Error
	}
	if e != nil || h.Type != kind || h.Target != dst || h.Code != code {
		t.Fatal(h, e)
	}
}

func waitFor(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRelay(t *testing.T) {
	m := local(t)
	h := protocol.Hash{1}
	a := join(t, m, h, false, true)
	b := join(t, m, h, true, true)
	delta, e := protocol.DecodePEX(recv(t, a, 9), 50, 50)
	if e != nil || len(delta.Added) != 1 || delta.Added[0].Addr != addr(b) || delta.Added[0].Flags != 12 {
		t.Fatal(delta, e)
	}
	request(t, a, addr(b))
	expect(t, a, addr(b), 0)
	expect(t, b, addr(a), 0)
	request(t, a, addr(a))
	expect(t, a, addr(a), protocol.NoSelf)
	c := join(t, m, h, false, false)
	other := join(t, m, protocol.Hash{2}, false, true)
	waitFor(t, func() bool { return m.Overview()["peers"] == 4 })
	request(t, a, addr(other))
	expect(t, a, addr(other), protocol.NotConnected)
	request(t, a, addr(c))
	expect(t, a, addr(c), protocol.NoSupport)
	request(t, a, netip.MustParseAddrPort("10.0.0.1:51413"))
	expect(t, a, netip.MustParseAddrPort("10.0.0.1:51413"), protocol.NoSuchPeer)
	request(t, a, addr(b))
	waitFor(t, func() bool { return m.stats.Totals()["holepunch_relays/rate_limited_dst"] == 1 })
	if m.stats.Totals()["holepunch_relays/success"] != 1 || m.Swarms(h.String())[0].Peers[0].IP != "127.0.*.*" {
		t.Fatal("quota or masking")
	}
}

func TestDiscardAndBan(t *testing.T) {
	m := local(t)
	a := join(t, m, protocol.Hash{1}, false, true)
	for _, id := range []byte{6, 7, 6, 7} {
		if _, e := a.Write([]byte{0, 0, 0, 2, id, 0}); e != nil {
			t.Fatal(e)
		}
	}
	b := make([]byte, 16)
	if n, e := a.Read(b); n != 0 || e == nil {
		t.Fatalf("unexpected response %x", b[:n])
	}
	totals := m.stats.Totals()
	if len(m.Bans()) != 1 || totals["dropped_data_messages/request"] != 2 || totals["dropped_data_messages/piece"] != 2 {
		t.Fatal(totals)
	}
}

func TestLimits(t *testing.T) {
	m := local(t)
	ip := netip.MustParseAddr("127.0.0.1")
	for i := range 17 {
		if m.acquire(ip, true) != (i < 16) {
			t.Fatal(i)
		}
	}
	for i := range 6 {
		// Consecutive time.Now calls may be identical on Windows.
		time.Sleep(time.Millisecond)
		if (m.admit(protocol.Hash{byte(i)}, ip, nil) != nil) != (i < 5) {
			t.Fatal(i)
		}
	}
	m.sweep(time.Now().Add(7*time.Hour), false)
	if len(m.Swarms("")) != 0 {
		t.Fatal("TTL")
	}
}
