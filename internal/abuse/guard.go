package abuse

import (
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

type Ban struct {
	IP       netip.Addr    `json:"ip"`
	Reason   string        `json:"reason"`
	Until    time.Time     `json:"until"`
	Duration time.Duration `json:"duration"`
}

type Event struct {
	IP     netip.Addr `json:"ip"`
	Reason string     `json:"reason"`
	Time   time.Time  `json:"time"`
}

type score struct {
	points float64
	last   time.Time
	ban    Ban
}

type network struct {
	connections, created int
	lastCreate, seen     time.Time
	rate                 *rate.Limiter
	perSwarm             map[string]int
}

// Guard owns admission counters. A successful Open, Create or Join must be
// paired with Close, Destroy or Leave respectively.
type Guard struct {
	mu                  sync.Mutex
	cfg                 config.AntiAbuse
	limits              config.Limits
	allow, white, black []netip.Prefix
	hashes              map[string]bool
	networks            map[netip.Prefix]*network
	scores              map[netip.Addr]*score
	events              []Event
	count               func(string)
	now                 func() time.Time
}

func prefixes(values []string) []netip.Prefix {
	out := make([]netip.Prefix, len(values))
	for i, s := range values {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

func contains(list []netip.Prefix, ip netip.Addr) bool {
	for _, p := range list {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

var reserved = prefixes([]string{
	"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
	"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
})
var global6 = netip.MustParsePrefix("2000::/3")

func New(c config.Config, count func(string)) *Guard {
	a := c.AntiAbuse
	g := &Guard{
		cfg:      a,
		limits:   c.Limits,
		allow:    prefixes(a.AllowPrivateCIDRs),
		white:    prefixes(a.IPWhitelist),
		black:    prefixes(a.IPBlacklist),
		hashes:   map[string]bool{},
		networks: map[netip.Prefix]*network{},
		scores:   map[netip.Addr]*score{},
		now:      time.Now,
		count:    count,
	}
	for _, h := range a.InfoHashList {
		g.hashes[strings.ToLower(h)] = true
	}
	return g
}

func (g *Guard) AllowedHash(h string) bool { return g.hashes[h] == (g.cfg.InfoHashMode == "whitelist") }
func (g *Guard) Safe(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() || contains(g.black, ip) {
		return false
	}
	if !g.cfg.BogonFilter || contains(g.allow, ip) {
		return true
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && (ip.Is4() || global6.Contains(ip)) && !contains(reserved, ip)
}

func (g *Guard) Prefix(ip netip.Addr) netip.Prefix {
	ip = ip.Unmap()
	n := g.limits.IPRateLimitIPv6Prefix
	if ip.Is4() {
		n = g.limits.IPRateLimitIPv4Prefix
	}
	return netip.PrefixFrom(ip, n).Masked()
}

func (g *Guard) Banned(ip netip.Addr) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.banned(ip.Unmap(), g.now())
}

func (g *Guard) banned(ip netip.Addr, now time.Time) bool {
	s := g.scores[ip]
	return s != nil && now.Before(s.ban.Until) && !contains(g.white, ip)
}

func (g *Guard) Open(ip netip.Addr, inbound bool) bool {
	ip = ip.Unmap()
	if !g.Safe(ip) {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if g.banned(ip, now) {
		return false
	}
	k := g.Prefix(ip)
	n := g.networks[k]
	if n == nil {
		if len(g.networks) >= max(16384, g.limits.MaxConnections*8) {
			return false
		}
		n = &network{rate: PerMinute(g.limits.NewConnRatePerIPPerMin), perSwarm: map[string]int{}}
		g.networks[k] = n
	}
	n.seen = now
	if !contains(g.white, ip) && (!n.rate.AllowN(now, 1) || n.connections >= g.limits.MaxConnectionsPerIP) {
		// A third party can suggest an endpoint via PeX. Do not attribute
		// relay-initiated connection attempts to the destination.
		if inbound {
			g.strike(ip, "reconnect_flood", g.cfg.Score.Points.ReconnectFlood, now)
		}
		return false
	}
	n.connections++
	return true
}

func (g *Guard) Close(ip netip.Addr) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.networks[g.Prefix(ip)].connections--
}

func (g *Guard) Create(ip netip.Addr) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := g.networks[g.Prefix(ip)]
	now := g.now()
	if !contains(g.white, ip) {
		if n.created >= g.limits.MaxSwarmsPerIP {
			return "rejected_limit"
		}
		if now.Sub(n.lastCreate) < g.limits.SwarmCreateCooldown {
			return "rejected_cooldown"
		}
	}
	n.created++
	n.lastCreate = now
	return ""
}

func (g *Guard) Destroy(ip netip.Addr) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.networks[g.Prefix(ip)].created--
}

func (g *Guard) Join(ip netip.Addr, hash string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := g.networks[g.Prefix(ip)]
	if n.perSwarm[hash] >= g.limits.MaxConnectionsPerIPPerSwarm && !contains(g.white, ip) {
		return false
	}
	n.perSwarm[hash]++
	return true
}

func (g *Guard) Leave(ip netip.Addr, hash string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := g.networks[g.Prefix(ip)]
	n.perSwarm[hash]--
	if n.perSwarm[hash] == 0 {
		delete(n.perSwarm, hash)
	}
}

func (g *Guard) Strike(ip netip.Addr, reason string, points int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.strike(ip.Unmap(), reason, points, g.now())
}

func (g *Guard) strike(ip netip.Addr, reason string, points int, now time.Time) bool {
	if g.count != nil {
		g.count(reason)
	}
	if len(g.events) >= 512 {
		g.events = g.events[1:]
	}
	g.events = append(g.events, Event{ip, reason, now})
	if contains(g.white, ip) || points == 0 {
		return false
	}
	if g.banned(ip, now) {
		return true
	}
	s := g.scores[ip]
	if s == nil {
		if len(g.scores) >= max(32768, g.limits.MaxConnections*16) {
			return true
		}
		s = &score{}
		g.scores[ip] = s
	}
	c := g.cfg.Score
	s.points = max(0, s.points-float64(now.Sub(s.last)/time.Minute)*float64(c.DecayPerMin)) + float64(points)
	s.last = now
	// Apply decay in complete minutes so consecutive frames score exactly.
	if s.points < float64(c.BanThreshold) {
		return false
	}
	d := c.InitialBanDuration
	if s.ban.Duration > 0 {
		next := float64(s.ban.Duration) * c.BackoffMultiplier
		if next >= float64(c.MaxBanDuration) {
			d = c.MaxBanDuration
		} else {
			d = time.Duration(next)
		}
	}
	s.ban = Ban{ip, reason, now.Add(d), d}
	s.points = 0
	return true
}

func (g *Guard) Merge(bans []Ban) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	for _, b := range bans {
		if !b.IP.IsValid() || contains(g.white, b.IP) || !b.Until.After(now) {
			continue
		}
		s := g.scores[b.IP]
		if s == nil || b.Until.After(s.ban.Until) {
			g.scores[b.IP] = &score{last: now, ban: b}
		}
	}
}

func (g *Guard) Bans() []Ban {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	out := []Ban{}
	for _, s := range g.scores {
		if s.ban.Until.After(now) {
			out = append(out, s.ban)
		}
	}
	slices.SortFunc(out, func(a, b Ban) int { return b.Until.Compare(a.Until) })
	return out
}

func (g *Guard) Events() []Event { g.mu.Lock(); defer g.mu.Unlock(); return slices.Clone(g.events) }
func (g *Guard) RestoreEvents(events []Event) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.events = slices.Clone(events[max(0, len(events)-512):])
}

func (g *Guard) Clean(retain time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	for k, n := range g.networks {
		if n.connections == 0 && n.created == 0 && now.Sub(n.seen) > time.Minute && now.Sub(n.lastCreate) > g.limits.SwarmCreateCooldown {
			delete(g.networks, k)
		}
	}
	for ip, s := range g.scores {
		if !s.ban.Until.After(now) && now.Sub(s.last) > max(time.Hour, g.cfg.Score.MaxBanDuration) {
			delete(g.scores, ip)
		}
	}
	g.events = slices.DeleteFunc(g.events, func(e Event) bool { return now.Sub(e.Time) > retain })
}
