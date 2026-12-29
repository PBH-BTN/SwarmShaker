package discovery

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/anacrolix/dht/v2"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
	"github.com/PBH-BTN/SwarmShaker/internal/metrics"
	"github.com/PBH-BTN/SwarmShaker/internal/protocol"
)

type Engine struct {
	cfg                    config.Config
	id                     protocol.PeerID
	safe                   func(netip.Addr) bool
	client                 *http.Client
	server                 *dht.Server
	dhtSlots, trackerSlots chan struct{}
	m                      *metrics.Metrics
	mu                     sync.Mutex
	status                 map[string]string
	next                   map[task]time.Time
}

type task struct {
	hash   protocol.Hash
	source string
}

func New(ctx context.Context, c config.Config, id protocol.PeerID, pc net.PacketConn, safe func(netip.Addr) bool, m *metrics.Metrics) (*Engine, error) {
	e := &Engine{
		cfg:          c,
		id:           id,
		safe:         safe,
		m:            m,
		dhtSlots:     make(chan struct{}, c.Discovery.DHT.MaxConcurrentAnnounces),
		trackerSlots: make(chan struct{}, c.Discovery.Tracker.MaxConcurrentAnnounces),
		status:       map[string]string{},
		next:         map[task]time.Time{},
	}
	e.client = &http.Client{
		Transport: &http.Transport{
			DialContext:            e.dial,
			IdleConnTimeout:        time.Minute,
			MaxIdleConns:           32,
			MaxResponseHeaderBytes: 65536,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if c.Discovery.DHT.Enabled {
		if pc == nil {
			return nil, errors.New("missing DHT socket")
		}
		if err := e.startDHT(ctx, pc); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func (e *Engine) Close() {
	if e.server != nil {
		e.server.Close()
	}
	e.client.CloseIdleConnections()
}

func (e *Engine) allowed(ip netip.Addr) bool {
	return (ip.Is4() || e.cfg.Server.EnableIPv6) && e.safe(ip)
}

func (e *Engine) resolve(ctx context.Context, addr string) ([]netip.AddrPort, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 {
		return nil, protocol.ErrInvalid
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var out []netip.AddrPort
	for _, ip := range ips {
		ip = ip.Unmap()
		if e.allowed(ip) {
			out = append(out, netip.AddrPortFrom(ip, uint16(p)))
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no allowed addresses")
	}
	return out, nil
}

func (e *Engine) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	addrs, err := e.resolve(ctx, addr)
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	for _, a := range addrs {
		var c net.Conn
		c, err = d.DialContext(ctx, network, a.String())
		if err == nil {
			return c, nil
		}
	}
	return nil, err
}

func (e *Engine) Status() map[string]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[string]string)
	for k, v := range e.status {
		out[k] = v
	}
	return out
}

func (e *Engine) Clean() {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	for k, t := range e.next {
		if t.Before(now) {
			delete(e.next, k)
		}
	}
}

func wait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// Preserve announce cooldowns across eviction and recreation of a swarm.
func (e *Engine) periodic(ctx context.Context, k task, slots chan struct{}, fn func() time.Duration) {
	for ctx.Err() == nil {
		e.mu.Lock()
		next := e.next[k]
		e.mu.Unlock()
		if !wait(ctx, time.Until(next)) {
			return
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		e.mu.Lock()
		if time.Now().Before(e.next[k]) {
			e.mu.Unlock()
			<-slots
			continue
		}
		e.next[k] = time.Now().Add(e.cfg.Limits.SwarmAnnounceCooldown)
		e.mu.Unlock()
		delay := fn()
		e.mu.Lock()
		e.next[k] = time.Now().Add(max(e.cfg.Limits.SwarmAnnounceCooldown, delay))
		e.mu.Unlock()
		<-slots
	}
}

func (e *Engine) Run(ctx context.Context, h protocol.Hash, add func(protocol.Peer)) {
	var wg sync.WaitGroup
	if e.server != nil {
		wg.Go(func() {
			c := e.cfg.Discovery.DHT
			var nextAnnounce time.Time
			e.periodic(ctx, task{h, "dht"}, e.dhtSlots, func() time.Duration {
				announce := !time.Now().Before(nextAnnounce)
				sub, cancel := context.WithTimeout(ctx, time.Minute)
				defer cancel()
				err := e.lookup(sub, h, announce, add)
				result := "success"
				if err != nil {
					result = "error"
				}
				e.m.Inc("dht_announces", result)
				if announce {
					nextAnnounce = time.Now().Add(c.AnnounceInterval)
				}
				return min(c.GetPeersInterval, time.Until(nextAnnounce))
			})
		})
	}
	t := e.cfg.Discovery.Tracker
	if t.Enabled {
		for _, raw := range t.DefaultTrackers {
			wg.Go(func() {
				u, _ := url.Parse(raw)
				label := u.Scheme + ":" + u.Host
				first := true
				e.periodic(ctx, task{h, raw}, e.trackerSlots, func() time.Duration {
					sub, cancel := context.WithTimeout(ctx, t.Timeout)
					defer cancel()
					call := e.requestHTTP
					if u.Scheme == "udp" {
						call = e.requestUDP
					}
					peers, d, err := call(sub, *u, h, first)
					result := "success"
					if err != nil {
						d = t.FailureBackoff
						result = "error"
					} else {
						first = false
						if d == 0 {
							d = t.DefaultInterval
						}
						for _, p := range peers {
							add(p)
						}
					}
					e.m.Inc("tracker_announces", label, result)
					e.mu.Lock()
					e.status[label] = result
					e.mu.Unlock()
					return max(t.MinInterval, d)
				})
			})
		}
	}
	wg.Wait()
}
