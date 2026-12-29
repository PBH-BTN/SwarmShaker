package swarm

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"time"

	"golang.org/x/time/rate"

	"github.com/PBH-BTN/SwarmShaker/internal/abuse"
	"github.com/PBH-BTN/SwarmShaker/internal/protocol"
)

type peer struct {
	s                               *swarm
	conn                            net.Conn
	remote, addr                    netip.AddrPort
	kind, direction, client         string
	hp, pex                         byte // peer's local extension IDs, for outbound messages only
	queue                           chan []byte
	done                            chan struct{}
	seen                            map[netip.AddrPort]byte
	sourceLimit, targetLimit, inPEX *rate.Limiter
}

func (m *Manager) session(c net.Conn, remote netip.AddrPort, kind string, expected *swarm) {
	defer c.Close()
	dir := "inbound"
	ctx := m.ctx
	if expected != nil {
		dir = "outbound"
		ctx = expected.ctx
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	cfg := m.cfg.Protocol
	ip := remote.Addr()
	c.SetDeadline(time.Now().Add(cfg.HandshakeTimeout))
	write := func(hash protocol.Hash) error {
		return protocol.WriteHandshake(c, hash, m.id, m.cfg.Discovery.DHT.Enabled)
	}
	if expected != nil && write(expected.hash) != nil {
		return
	}
	h, err := protocol.ReadHandshake(c)
	if err == nil && h.ID == m.id {
		// An external mapping may not be known until a self-dial connects.
		m.stats.Inc("connections", kind, dir, "self")
		return
	}
	if err != nil || expected != nil && h.Hash != expected.hash {
		m.badHandshake(ctx, ip, kind, dir, err)
		return
	}
	if !h.Extended && cfg.DropUnsupportedPeers {
		m.stats.Inc("connections", kind, dir, "unsupported")
		return
	}
	s := m.admit(h.Hash, ip, expected)
	if s == nil {
		m.stats.Inc("connections", kind, dir, "rejected")
		return
	}
	defer func() {
		s.mu.Lock()
		s.members--
		if s.members == 0 {
			s.last = time.Now()
		}
		s.mu.Unlock()
		m.guard.Leave(ip, s.key)
	}()
	closeOnEvict := context.AfterFunc(s.ctx, func() { c.Close() })
	defer closeOnEvict()
	if expected == nil && write(h.Hash) != nil {
		return
	}
	c.SetDeadline(time.Now().Add(cfg.ExtHandshakeTimeout))
	r := bufio.NewReaderSize(c, cfg.ReadBufferBytes)
	lim := m.cfg.Limits
	p := &peer{
		s:           s,
		conn:        c,
		remote:      remote,
		addr:        remote,
		kind:        kind,
		direction:   dir,
		queue:       make(chan []byte, 32),
		done:        make(chan struct{}),
		seen:        map[netip.AddrPort]byte{},
		sourceLimit: abuse.PerMinute(lim.MaxHolepunchPerPeerPerMin),
		targetLimit: abuse.PerMinute(lim.MaxHolepunchPerTargetPerMin),
		inPEX:       abuse.PerMinute(cfg.PEX.MaxInboundPerPeerPerMin),
	}
	if h.Extended {
		b, e := protocol.Hello(m.cfg.Server.ClientName, m.cfg.Server.AdvertisedPort(), ip, cfg.PEX.Enabled, cfg.Holepunch.Enabled)
		if e != nil {
			return
		}
		if _, e = c.Write(protocol.Extension(0, b)); e != nil {
			return
		}
		if e = p.negotiate(r); e != nil {
			if !m.guard.Banned(ip) {
				m.badHandshake(s.ctx, ip, kind, dir, e)
			}
			return
		}
	}
	if cfg.DropUnsupportedPeers && p.pex == 0 && p.hp == 0 {
		m.stats.Inc("connections", kind, dir, "unsupported")
		return
	}
	if m.guard.Banned(ip) || !p.register() {
		return
	}
	defer p.remove()
	m.stats.Inc("connections", kind, dir, "accepted")
	s.start()
	c.SetDeadline(time.Time{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer c.Close()
		p.writer()
	}()
	p.read(r)
	close(p.done)
	c.Close()
	<-done
}

func (m *Manager) badHandshake(ctx context.Context, ip netip.Addr, kind, dir string, err error) {
	if ctx.Err() != nil {
		return
	}
	reason, pts := "invalid_handshake", m.cfg.AntiAbuse.Score.Points.InvalidHandshake
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		reason, pts = "handshake_timeout", m.cfg.AntiAbuse.Score.Points.HandshakeTimeout
	}
	m.stats.Inc("connections", kind, dir, reason)
	if dir == "inbound" {
		m.guard.Strike(ip, reason, pts)
	}
}

func (p *peer) negotiate(r *bufio.Reader) error {
	cfg := p.s.m.cfg.Protocol
	for {
		f, e := protocol.ReadFrame(r, cfg.MaxMessageSizeBytes)
		if e != nil {
			return e
		}
		if p.discard(f) {
			return protocol.ErrInvalid
		}
		if f.ID != protocol.Extended || f.Extension != 0 {
			continue
		}
		ext, e := protocol.DecodeHello(f.Payload)
		if e != nil {
			return e
		}
		p.client = ext.Client
		if p.kind == "tcp" && p.direction == "inbound" && ext.Port != 0 {
			p.addr = netip.AddrPortFrom(p.remote.Addr(), ext.Port)
		}
		if cfg.PEX.Enabled {
			p.pex = ext.Map["ut_pex"]
		}
		if cfg.Holepunch.Enabled {
			p.hp = ext.Map["ut_holepunch"]
		}
		return nil
	}
}

func (p *peer) flags() byte {
	var f byte
	if p.kind == "utp" {
		f |= protocol.FlagUTP
	}
	if p.hp != 0 {
		f |= protocol.FlagHolepunch
	}
	return f
}

func (p *peer) register() bool {
	s := p.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil || s.peers[p.addr] != nil {
		return false
	}
	s.peers[p.addr] = p
	s.last = time.Now()
	p.gauge(1)
	return true
}

func (p *peer) remove() {
	s := p.s
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.peers, p.addr)
	p.gauge(-1)
}

func (p *peer) gauge(delta float64) {
	s := p.s
	m := s.m.stats
	m.Peers.WithLabelValues(p.kind, p.direction, strconv.FormatBool(p.hp != 0)).Add(delta)
	if m.PerSwarm != nil && s.ctx.Err() == nil {
		m.PerSwarm.WithLabelValues(s.key).Set(float64(len(s.peers)))
	}
}

func (p *peer) enqueue(data []byte) bool {
	select {
	case p.queue <- data:
		return true
	default:
		return false
	}
}

func (p *peer) sendHP(kind byte, target netip.AddrPort, code uint32) {
	b, err := (protocol.Holepunch{Type: kind, Target: target, Code: code}).Encode()
	if err == nil {
		p.enqueue(protocol.Extension(p.hp, b))
	}
}

func (p *peer) writer() {
	cfg := p.s.m.cfg.Protocol
	w := bufio.NewWriterSize(p.conn, cfg.WriteBufferBytes)
	tick := time.NewTicker(cfg.KeepaliveInterval)
	defer tick.Stop()
	for {
		var b []byte
		select {
		case <-p.s.ctx.Done():
			return
		case <-p.done:
			return
		case b = <-p.queue:
		case <-tick.C:
			b = protocol.Keepalive()
		}
		p.conn.SetWriteDeadline(time.Now().Add(cfg.HandshakeTimeout))
		if _, err := w.Write(b); err != nil {
			return
		}
		if w.Flush() != nil {
			return
		}
	}
}

func (p *peer) strike(reason string, points int) bool {
	return p.s.m.guard.Strike(p.remote.Addr(), reason, points)
}

func (p *peer) discard(f protocol.Frame) bool {
	var kind string
	switch f.ID {
	case protocol.Piece:
		kind = "piece"
	case protocol.Request:
		kind = "request"
	default:
		return false
	}
	m := p.s.m
	m.stats.Inc("dropped_data_messages", kind)
	return p.strike("unexpected_"+kind, m.cfg.AntiAbuse.Score.Points.UnexpectedPieceOrRequest)
}

func (p *peer) read(r *bufio.Reader) {
	m := p.s.m
	cfg := m.cfg.Protocol
	for {
		p.conn.SetReadDeadline(time.Now().Add(cfg.PeerIdleTimeout))
		f, err := protocol.ReadFrame(r, cfg.MaxMessageSizeBytes)
		if err != nil || m.guard.Banned(p.remote.Addr()) || p.discard(f) {
			return
		}
		if f.ID != protocol.Extended {
			continue
		}
		switch f.Extension {
		case 0:
			if !p.update(f.Payload) {
				return
			}
		case protocol.HolepunchID:
			if !cfg.Holepunch.Enabled || p.hp == 0 {
				continue
			}
			h, err := protocol.DecodeHolepunch(f.Payload)
			if err != nil {
				p.strike("invalid_holepunch", m.cfg.AntiAbuse.Score.Points.InvalidHandshake)
				return
			}
			p.s.route(p, h)
		case protocol.PEXID:
			if !cfg.PEX.Enabled || p.pex == 0 {
				continue
			}
			if !p.inPEX.Allow() {
				m.stats.Inc("pex_messages", "inbound", "rate_limited")
				if p.strike("pex_flood", m.cfg.AntiAbuse.Score.Points.PEXFlood) {
					return
				}
				continue
			}
			msg, err := protocol.DecodePEX(f.Payload, cfg.PEX.MaxAddedPerMsg, cfg.PEX.MaxDroppedPerMsg)
			if err != nil {
				m.stats.Inc("pex_messages", "inbound", "invalid")
				return
			}
			for _, candidate := range msg.Added {
				p.s.offer(candidate)
			}
			m.stats.Inc("pex_messages", "inbound", "success")
			p.s.mu.Lock()
			p.s.last = time.Now()
			p.s.mu.Unlock()
		}
		if m.guard.Banned(p.remote.Addr()) {
			return
		}
	}
}

// BEP 10 allows incremental remapping, including disabling an extension with ID 0.
func (p *peer) update(data []byte) bool {
	ext, err := protocol.DecodeHello(data)
	if err != nil {
		return false
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	cfg := p.s.m.cfg.Protocol
	p.gauge(-1)
	if id, ok := ext.Map["ut_pex"]; ok && cfg.PEX.Enabled {
		p.pex = id
		clear(p.seen)
	}
	if id, ok := ext.Map["ut_holepunch"]; ok && cfg.Holepunch.Enabled {
		p.hp = id
	}
	p.gauge(1)
	return (p.pex == 0 || p.pex != p.hp) && (!cfg.DropUnsupportedPeers || p.pex != 0 || p.hp != 0)
}
