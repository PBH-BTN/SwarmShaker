package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"

	"github.com/anacrolix/dht/v2"
	"github.com/anacrolix/dht/v2/krpc"
	"github.com/anacrolix/torrent/iplist"

	"github.com/PBH-BTN/SwarmShaker/internal/protocol"
)

type blocklist struct{ safe func(netip.Addr) bool }

func (b blocklist) NumRanges() int { return 1 }
func (b blocklist) Lookup(ip net.IP) (iplist.Range, bool) {
	a, ok := netip.AddrFromSlice(ip)
	return iplist.Range{}, !ok || !b.safe(a.Unmap())
}

func (e *Engine) startDHT(ctx context.Context, pc net.PacketConn) error {
	c := dht.NewDefaultServerConfig()
	c.Conn = pc
	c.PublicIP = net.ParseIP(e.cfg.Server.PublicIP)
	c.IPBlocklist = blocklist{e.allowed}
	c.OnQuery = func(q *krpc.Msg, _ net.Addr) bool {
		switch q.Q {
		case "ping", "find_node", "get_peers", "announce_peer":
			return true
		}
		return false
	}
	c.StartingNodes = func() ([]dht.Addr, error) {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		var nodes []dht.Addr
		for _, host := range e.cfg.Discovery.DHT.BootstrapNodes {
			addrs, _ := e.resolve(ctx, host)
			for _, a := range addrs {
				nodes = append(nodes, dht.NewAddr(net.UDPAddrFromAddrPort(a)))
			}
		}
		if len(nodes) == 0 {
			return nil, errors.New("no DHT bootstrap addresses")
		}
		return nodes, nil
	}
	var err error
	e.server, err = dht.NewServer(c)
	return err
}

func (e *Engine) lookup(ctx context.Context, h protocol.Hash, announce bool, add func(protocol.Peer)) error {
	var opts []dht.AnnounceOpt
	if announce {
		opts = append(opts, dht.AnnouncePeer(dht.AnnouncePeerOpts{Port: e.cfg.Server.AdvertisedPort()}))
	}
	a, err := e.server.AnnounceTraversal(h, opts...)
	if err != nil {
		return err
	}
	defer a.Close()
	// Closing the result channel only signals that traversal finished. An
	// announce also needs at least one responding node with a write token.
	usableReply := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case result, ok := <-a.Peers:
			if !ok {
				if !usableReply {
					return errors.New("DHT traversal completed without a usable response")
				}
				return nil
			}
			usableReply = usableReply || !announce || result.Token != nil
			for _, p := range result.Peers {
				if p.Port > 0 && p.Port <= 65535 {
					add(protocol.Peer{Addr: p.UDP().AddrPort()})
				}
			}
		}
	}
}

func (e *Engine) Nodes() int {
	if e.server == nil {
		return 0
	}
	return e.server.NumNodes()
}
