package transport

import (
	"context"
	"net"
	"net/netip"
	"strconv"

	"github.com/anacrolix/utp"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

type Listeners struct {
	TCP  net.Listener
	UTP  *utp.Socket
	DHT  net.PacketConn
	self map[netip.AddrPort]struct{}
}

// PeX can echo the relay's endpoint back to it. A wildcard listener also
// accepts connections to the addresses assigned to individual interfaces.
func localEndpoints(s config.Server) map[netip.AddrPort]struct{} {
	endpoints := make(map[netip.AddrPort]struct{})
	add := func(ip netip.Addr, port int) {
		if ip.IsValid() && !ip.IsUnspecified() {
			endpoints[netip.AddrPortFrom(ip.Unmap(), uint16(port))] = struct{}{}
		}
	}
	if public, err := netip.ParseAddr(s.PublicIP); err == nil {
		add(public, s.AdvertisedPort())
	}
	listen, _ := netip.ParseAddr(s.ListenAddr)
	if listen.IsUnspecified() {
		addrs, _ := net.InterfaceAddrs()
		for _, a := range addrs {
			if prefix, err := netip.ParsePrefix(a.String()); err == nil {
				add(prefix.Addr(), s.Port)
			}
		}
	} else {
		add(listen, s.Port)
		add(listen, s.AdvertisedPort())
	}
	return endpoints
}

func (l *Listeners) IsSelf(addr netip.AddrPort) bool {
	_, ok := l.self[addr]
	return ok
}

func Listen(c config.Config) (*Listeners, error) {
	s := c.Server
	host, suffix := s.ListenAddr, "4"
	if s.EnableIPv6 {
		suffix = ""
		if host == "0.0.0.0" {
			host = "::"
		}
	}
	addr := net.JoinHostPort(host, strconv.Itoa(s.Port))
	l := &Listeners{self: localEndpoints(s)}
	var err error
	defer func() {
		if err != nil {
			l.Close()
		}
	}()
	if s.EnableTCP {
		l.TCP, err = net.Listen("tcp"+suffix, addr)
		if err != nil {
			return nil, err
		}
	}
	if s.EnableUTP {
		var pc net.PacketConn
		pc, err = net.ListenPacket("udp"+suffix, addr)
		if err != nil {
			return nil, err
		}
		if s.MuxUDP && c.Discovery.DHT.Enabled {
			pc, l.DHT = split(pc)
		}
		l.UTP, err = utp.NewSocketFromPacketConn(pc)
		if err != nil {
			pc.Close()
			return nil, err
		}
	}
	if c.Discovery.DHT.Enabled && l.DHT == nil {
		if !s.MuxUDP {
			addr = net.JoinHostPort(host, strconv.Itoa(c.Discovery.DHT.Port))
		}
		l.DHT, err = net.ListenPacket("udp"+suffix, addr)
		if err != nil {
			return nil, err
		}
	}
	return l, nil
}

func (l *Listeners) Close() {
	if l.TCP != nil {
		l.TCP.Close()
	}
	if l.UTP != nil {
		l.UTP.CloseNow()
	}
	if l.DHT != nil {
		l.DHT.Close()
	}
}

func (l *Listeners) Dial(ctx context.Context, a netip.AddrPort, preferUTP bool) (net.Conn, string, error) {
	if l.UTP != nil && (preferUTP || l.TCP == nil) {
		c, e := l.UTP.DialContext(ctx, "udp", a.String())
		return c, "utp", e
	}
	var dialer net.Dialer
	c, e := dialer.DialContext(ctx, "tcp", a.String())
	return c, "tcp", e
}
