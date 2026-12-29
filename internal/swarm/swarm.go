package swarm

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/PBH-BTN/SwarmShaker/internal/abuse"
	"github.com/PBH-BTN/SwarmShaker/internal/protocol"
)

type swarm struct {
	m          *Manager
	ctx        context.Context
	cancel     context.CancelFunc
	once       sync.Once
	hash       protocol.Hash
	key        string
	owner      netip.Addr
	created    time.Time
	hp         *rate.Limiter
	candidates chan protocol.Peer

	// Readers and writers never perform network I/O under this lock.
	mu              sync.Mutex
	members         int // includes reserved slots during extension negotiation
	last            time.Time
	peers           map[netip.AddrPort]*peer
	pending         map[netip.AddrPort]bool
	success, failed uint64
}

func newSwarm(m *Manager, h protocol.Hash, ip netip.Addr) *swarm {
	ctx, cancel := context.WithCancel(m.ctx)
	now := time.Now()
	return &swarm{
		m:          m,
		ctx:        ctx,
		cancel:     cancel,
		hash:       h,
		key:        h.String(),
		owner:      ip,
		created:    now,
		last:       now,
		peers:      make(map[netip.AddrPort]*peer),
		pending:    make(map[netip.AddrPort]bool),
		candidates: make(chan protocol.Peer, m.cfg.Limits.MaxPendingCandidatesPerSwarm),
		hp:         abuse.PerMinute(m.cfg.Limits.MaxHolepunchPerSwarmPerMin),
	}
}

func (s *swarm) start() {
	s.once.Do(func() {
		s.m.wg.Go(func() { s.m.discovery.Run(s.ctx, s.hash, s.offer) })
		s.m.wg.Go(s.dialLoop)
		if s.m.cfg.Protocol.PEX.Enabled {
			s.m.wg.Go(s.pexLoop)
		}
	})
}

func (s *swarm) offer(p protocol.Peer) {
	a := p.Addr
	ip := a.Addr().Unmap()
	m := s.m
	if s.ctx.Err() != nil || !a.IsValid() || a.Port() == 0 || ip.Is6() && !m.cfg.Server.EnableIPv6 || !m.guard.Safe(ip) || m.guard.Banned(ip) {
		return
	}
	if (ip.String() == m.cfg.Server.PublicIP || ip.String() == m.cfg.Server.ListenAddr) && int(a.Port()) == m.cfg.Server.AdvertisedPort() {
		return
	}
	p.Addr = netip.AddrPortFrom(ip, a.Port())
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peers[p.Addr] != nil || s.pending[p.Addr] || len(s.pending) >= cap(s.candidates) {
		return
	}
	s.pending[p.Addr] = true
	s.candidates <- p
}

func (s *swarm) dialLoop() {
	m := s.m
	for {
		var p protocol.Peer
		select {
		case <-s.ctx.Done():
			return
		case p = <-s.candidates:
		}
		if m.dialRate.Wait(s.ctx) != nil {
			return
		}
		select {
		case <-s.ctx.Done():
			return
		case m.dials <- struct{}{}:
		}
		m.wg.Go(func() {
			c, kind := s.dial(p)
			if c == nil {
				return
			}
			defer m.release(p.Addr.Addr(), false)
			m.session(c, p.Addr, kind, s)
		})
	}
}

func (s *swarm) dial(p protocol.Peer) (net.Conn, string) {
	m := s.m
	defer func() {
		<-m.dials
		s.mu.Lock()
		delete(s.pending, p.Addr)
		s.mu.Unlock()
	}()
	s.mu.Lock()
	skip := s.members >= m.cfg.Limits.MaxPeersPerSwarm || s.peers[p.Addr] != nil
	s.mu.Unlock()
	if skip || s.ctx.Err() != nil || !m.acquire(p.Addr.Addr(), false) {
		return nil, ""
	}
	ctx, cancel := context.WithTimeout(s.ctx, m.cfg.Limits.DialTimeout)
	defer cancel()
	c, kind, err := m.sockets.Dial(ctx, p.Addr, p.Flags&protocol.FlagUTP != 0)
	if err != nil {
		m.release(p.Addr.Addr(), false)
		m.stats.Inc("connections", kind, "outbound", "dial_error")
		return nil, kind
	}
	return c, kind
}

func (s *swarm) pexLoop() {
	t := time.NewTicker(s.m.cfg.Protocol.PEX.Interval)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			s.broadcast()
		}
	}
}

func (s *swarm) broadcast() {
	cfg := s.m.cfg.Protocol.PEX
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, dst := range s.peers {
		if dst.pex == 0 {
			continue
		}
		var delta protocol.PEX
		for addr, p := range s.peers {
			if p == dst {
				continue
			}
			flags := p.flags()
			if old, ok := dst.seen[addr]; !ok || old != flags {
				delta.Added = append(delta.Added, protocol.Peer{Addr: addr, Flags: flags})
				if len(delta.Added) == cfg.MaxAddedPerMsg {
					break
				}
			}
		}
		for addr := range dst.seen {
			if s.peers[addr] == nil {
				delta.Dropped = append(delta.Dropped, addr)
				if len(delta.Dropped) == cfg.MaxDroppedPerMsg {
					break
				}
			}
		}
		if len(delta.Added)+len(delta.Dropped) == 0 {
			continue
		}
		b, err := delta.Encode()
		if err != nil || !dst.enqueue(protocol.Extension(dst.pex, b)) {
			s.m.stats.Inc("pex_messages", "outbound", "dropped")
			continue
		}
		for _, p := range delta.Added {
			dst.seen[p.Addr] = p.Flags
		}
		for _, a := range delta.Dropped {
			delete(dst.seen, a)
		}
		s.m.stats.Inc("pex_messages", "outbound", "success")
	}
}

func (s *swarm) route(a *peer, h protocol.Holepunch) {
	if h.Type != protocol.Rendezvous {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.m
	if a.hp == 0 || s.peers[a.addr] != a || s.ctx.Err() != nil {
		return
	}
	target := h.Target
	fail := func(reason string, code uint32) {
		s.failed++
		m.stats.Inc("holepunch_relays", reason)
		if code != 0 {
			a.sendHP(protocol.Error, target, code)
		}
	}
	flood := func(reason string) {
		fail(reason, 0)
		a.strike("holepunch_flood", m.cfg.AntiAbuse.Score.Points.HolepunchFlood)
	}
	if !a.sourceLimit.Allow() {
		flood("rate_limited_src")
		return
	}
	if !m.globalHP.Allow() {
		flood("rate_limited_global")
		return
	}
	if target.Port() == 0 || !m.guard.Safe(target.Addr()) {
		fail("invalid_target", protocol.NoSuchPeer)
		a.strike("bogon_target", m.cfg.AntiAbuse.Score.Points.BogonTarget)
		return
	}
	if target == a.addr || target == a.remote {
		fail("no_self", protocol.NoSelf)
		return
	}
	b := s.peers[target]
	if b == nil || m.guard.Banned(target.Addr()) {
		fail("not_connected", protocol.NotConnected)
		return
	}
	if b.hp == 0 {
		fail("no_support", protocol.NoSupport)
		return
	}
	if !b.targetLimit.Allow() {
		flood("rate_limited_dst")
		return
	}
	if !s.hp.Allow() {
		flood("rate_limited_swarm")
		return
	}
	// All queue producers hold s.mu. Reserve capacity for both before sending either.
	if len(a.queue) == cap(a.queue) || len(b.queue) == cap(b.queue) {
		fail("backpressure", 0)
		return
	}
	a.sendHP(protocol.Connect, b.addr, 0)
	b.sendHP(protocol.Connect, a.addr, 0)
	s.last = time.Now()
	s.success++
	m.stats.Inc("holepunch_relays", "success")
}
