package swarm

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"runtime"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/PBH-BTN/SwarmShaker/internal/abuse"
	"github.com/PBH-BTN/SwarmShaker/internal/config"
	"github.com/PBH-BTN/SwarmShaker/internal/discovery"
	"github.com/PBH-BTN/SwarmShaker/internal/metrics"
	"github.com/PBH-BTN/SwarmShaker/internal/protocol"
	"github.com/PBH-BTN/SwarmShaker/internal/store"
	"github.com/PBH-BTN/SwarmShaker/internal/transport"
)

type Manager struct {
	cfg                config.Config
	ctx                context.Context
	cancel             context.CancelFunc
	started            time.Time
	id                 protocol.PeerID
	guard              *abuse.Guard
	stats              *metrics.Metrics
	storage            store.Store
	previous           store.Snapshot
	discovery          *discovery.Engine
	sockets            *transport.Listeners
	dials              chan struct{}
	dialRate, globalHP *rate.Limiter
	wg                 sync.WaitGroup
	mu                 sync.Mutex
	inbound, outbound  int
	swarms             map[protocol.Hash]*swarm
}

func New(parent context.Context, c config.Config, l *transport.Listeners, db store.Store, stats *metrics.Metrics) (*Manager, error) {
	id, err := protocol.NewPeerID(c.Server.PeerIDPrefix)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	lim := c.Limits
	m := &Manager{
		cfg: c, started: time.Now(), ctx: ctx, cancel: cancel,
		id: id, stats: stats, sockets: l, storage: db,
		swarms:   make(map[protocol.Hash]*swarm),
		dials:    make(chan struct{}, lim.MaxConcurrentDials),
		dialRate: rate.NewLimiter(rate.Limit(lim.DialRatePerSec), 1),
		globalHP: rate.NewLimiter(rate.Limit(lim.MaxGlobalHolepunchPerSec), lim.MaxGlobalHolepunchPerSec),
	}
	m.guard = abuse.New(c, func(reason string) { stats.Inc("abuse_events", reason) })
	if db != nil {
		if err = m.restore(ctx); err != nil {
			cancel()
			return nil, err
		}
	}
	m.discovery, err = discovery.New(ctx, c, id, l.DHT, m.guard.Safe, stats)
	if err != nil {
		cancel()
		return nil, err
	}
	return m, nil
}

// Run owns the listeners. Shutdown first cancels the producers, then waits
// for peer I/O to finish before the final snapshot.
func (m *Manager) Run() error {
	defer m.cancel()
	errs := make(chan error, 2)
	serve := func(l net.Listener, kind string) {
		m.wg.Go(func() {
			for {
				conn, err := l.Accept()
				if err != nil {
					if m.ctx.Err() == nil {
						errs <- err
					}
					return
				}
				a, err := netip.ParseAddrPort(conn.RemoteAddr().String())
				if err != nil || !m.acquire(a.Addr().Unmap(), true) {
					m.stats.Inc("connections", kind, "inbound", "rejected")
					conn.Close()
					continue
				}
				a = netip.AddrPortFrom(a.Addr().Unmap(), a.Port())
				m.wg.Go(func() { defer m.release(a.Addr(), true); m.session(conn, a, kind, nil) })
			}
		})
	}
	if m.sockets.TCP != nil {
		serve(m.sockets.TCP, "tcp")
	}
	if m.sockets.UTP != nil {
		serve(m.sockets.UTP, "utp")
	}
	m.wg.Go(m.maintenance)
	if m.storage != nil {
		m.wg.Go(m.persist)
	}
	var err error
	select {
	case err = <-errs:
		m.cancel()
	case <-m.ctx.Done():
	}
	// DHT owns its PacketConn. Mark the server closed before the shared UDP
	// listener is released, otherwise a read error is treated as fatal.
	m.discovery.Close()
	m.sockets.Close()
	m.wg.Wait()
	if m.storage != nil {
		ctx, cancel := context.WithTimeout(context.Background(), m.cfg.Server.ShutdownTimeout)
		defer cancel()
		err = errors.Join(err, m.syncBans(ctx), m.save(ctx))
	}
	return err
}

func (m *Manager) acquire(ip netip.Addr, in bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cfg.Limits
	if m.ctx.Err() != nil ||
		m.inbound+m.outbound >= c.MaxConnections ||
		in && m.inbound >= c.MaxInboundConnections ||
		!in && m.outbound >= c.MaxOutboundConnections ||
		!m.guard.Open(ip, in) {
		return false
	}
	if in {
		m.inbound++
	} else {
		m.outbound++
	}
	return true
}

func (m *Manager) release(ip netip.Addr, in bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.guard.Close(ip)
	if in {
		m.inbound--
	} else {
		m.outbound--
	}
}

func (m *Manager) admit(h protocol.Hash, ip netip.Addr, expected *swarm) *swarm {
	m.mu.Lock()
	defer m.mu.Unlock()
	reject := func(reason string) *swarm { m.stats.Inc("swarms", reason); return nil }
	if m.ctx.Err() != nil || !m.guard.AllowedHash(h.String()) {
		return reject("rejected_policy")
	}
	s := m.swarms[h]
	if expected != nil && s != expected {
		return nil
	}
	if s == nil {
		if len(m.swarms) >= m.cfg.Limits.MaxSwarms {
			return reject("rejected_limit")
		}
		if reason := m.guard.Create(ip); reason != "" {
			return reject(reason)
		}
		s = newSwarm(m, h, ip)
		m.swarms[h] = s
		m.stats.Swarms.Inc()
		m.stats.Inc("swarms", "created")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.members >= m.cfg.Limits.MaxPeersPerSwarm || !m.guard.Join(ip, s.key) {
		return reject("rejected_limit")
	}
	s.members++
	return s
}

func (m *Manager) evict(s *swarm, reason string) {
	delete(m.swarms, s.hash)
	s.cancel()
	m.guard.Destroy(s.owner)
	m.stats.Swarms.Dec()
	m.stats.Inc("swarms", reason)
	if g := m.stats.PerSwarm; g != nil {
		g.DeleteLabelValues(s.key)
	}
}

func (m *Manager) sweep(now time.Time, pressure bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var oldest *swarm
	var oldestAt time.Time
	for _, s := range m.swarms {
		s.mu.Lock()
		last, empty := s.last, s.members == 0
		s.mu.Unlock()
		switch {
		case now.Sub(s.created) >= m.cfg.Limits.MaxSwarmDuration:
			m.evict(s, "expired_max_duration")
		case empty && now.Sub(last) >= m.cfg.Limits.SwarmIdleTimeout:
			m.evict(s, "expired_idle")
		case pressure && (oldest == nil || last.Before(oldestAt)):
			oldest = s
			oldestAt = last
		}
	}
	if oldest != nil {
		m.evict(oldest, "evicted_memory")
	}
}

func (m *Manager) maintenance() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	clean := time.NewTicker(time.Minute)
	defer clean.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case now := <-t.C:
			var mem runtime.MemStats
			if m.cfg.Limits.MaxMemoryMB > 0 {
				runtime.ReadMemStats(&mem)
			}
			m.sweep(now, mem.HeapAlloc > uint64(m.cfg.Limits.MaxMemoryMB)<<20)
			m.stats.Bans.Set(float64(len(m.guard.Bans())))
			m.stats.Nodes.Set(float64(m.discovery.Nodes()))
		case <-clean.C:
			m.guard.Clean(m.retention())
			m.discovery.Clean()
		}
	}
}

func (m *Manager) persist() {
	snap := time.NewTicker(m.cfg.Storage.SnapshotInterval)
	defer snap.Stop()
	bans := time.NewTicker(m.cfg.Storage.BanSyncInterval)
	defer bans.Stop()
	for {
		var err error
		var op string
		select {
		case <-m.ctx.Done():
			return
		case <-snap.C:
			op = "snapshot"
			err = m.save(m.ctx)
		case <-bans.C:
			op = "bans"
			err = m.syncBans(m.ctx)
		}
		if err != nil && m.ctx.Err() == nil {
			m.stats.Inc("store_errors", op)
			slog.Warn("state persistence failed", "operation", op, "error", err)
		}
	}
}
