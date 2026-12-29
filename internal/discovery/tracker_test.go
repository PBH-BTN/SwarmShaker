package discovery

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
	"time"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
	"github.com/PBH-BTN/SwarmShaker/internal/metrics"
	"github.com/PBH-BTN/SwarmShaker/internal/protocol"
)

func TestTrackers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cfg := config.Defaults()
	cfg.Discovery.DHT.Enabled = false
	id := protocol.PeerID{10}
	h := protocol.Hash{255, 0, 1}
	e, err := New(ctx, cfg, id, nil, netip.Addr.IsLoopback, metrics.New(false))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	target := netip.MustParseAddrPort("8.8.8.8:4000")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("info_hash") != string(h[:]) ||
			q.Get("peer_id") != string(id[:]) ||
			q.Get("left") != "1" ||
			q.Get("downloaded") != "0" ||
			q.Get("uploaded") != "0" ||
			q.Get("event") != "started" {
			t.Error(q)
		}
		b := protocol.AppendCompact([]byte("d8:intervali60e12:min intervali600e5:peers6:"), target)
		w.Write(append(b, 'e'))
	}))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	peers, d, err := e.requestHTTP(ctx, *u, h, true)
	if err != nil || len(peers) != 1 || peers[0].Addr != target || d != 600*time.Second {
		t.Fatal(peers, d, err)
	}
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		var buf [100]byte
		for i := range 2 {
			n, addr, err := pc.ReadFrom(buf[:])
			if err != nil {
				return
			}
			resp := make([]byte, 16)
			copy(resp[:8], buf[8:16])
			if i == 0 {
				if n != 16 || be.Uint64(buf[:]) != 0x41727101980 {
					t.Error("connect")
				}
				be.PutUint64(resp[8:], 42)
			} else {
				if n != 98 ||
					be.Uint64(buf[:]) != 42 ||
					be.Uint64(buf[64:]) != 1 ||
					be.Uint64(buf[56:]) != 0 ||
					be.Uint64(buf[72:]) != 0 ||
					be.Uint32(buf[80:]) != 2 ||
					be.Uint16(buf[96:]) != 51413 {
					t.Error("announce")
				}
				be.PutUint32(resp[8:], 900)
				resp = protocol.AppendCompact(append(resp, 0, 0, 0, 0), target)
			}
			pc.WriteTo(resp, addr)
		}
	}()
	peers, d, err = e.requestUDP(ctx, url.URL{Host: pc.LocalAddr().String()}, h, true)
	if err != nil || len(peers) != 1 || peers[0].Addr != target || d != 900*time.Second {
		t.Fatal(peers, d, err)
	}
}
