package swarm

import (
	"context"
	"encoding/json"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/PBH-BTN/SwarmShaker/internal/store"
)

type PeerInfo struct {
	IP        string `json:"ip"`
	Port      uint16 `json:"port,omitempty"`
	Client    string `json:"client"`
	Transport string `json:"transport"`
	Direction string `json:"direction"`
	PEX       bool   `json:"pex"`
	Holepunch bool   `json:"holepunch"`
}

type SwarmInfo struct {
	Hash    string     `json:"info_hash"`
	Created time.Time  `json:"created"`
	Last    time.Time  `json:"last_activity"`
	TTL     int64      `json:"ttl_seconds"`
	Online  int        `json:"online"`
	Capable int        `json:"holepunch"`
	Success uint64     `json:"success"`
	Failed  uint64     `json:"failed"`
	Peers   []PeerInfo `json:"peers,omitempty"`
}

func (m *Manager) mask(ip netip.Addr) string {
	ip = ip.Unmap()
	if !m.cfg.Web.MaskPeerIPs {
		return ip.String()
	}
	if ip.Is4() {
		v := strings.Split(ip.String(), ".")
		return v[0] + "." + v[1] + ".*.*"
	}
	return netip.PrefixFrom(ip, 48).Masked().String()
}

func (m *Manager) Swarms(filter string) []SwarmInfo {
	out := []SwarmInfo{}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.swarms {
		if filter != "" && s.key != filter {
			continue
		}
		s.mu.Lock()
		row := SwarmInfo{
			Hash:    s.key,
			Created: s.created,
			Last:    s.last,
			Online:  len(s.peers),
			TTL:     max(0, int64(time.Until(s.created.Add(m.cfg.Limits.MaxSwarmDuration)).Seconds())),
			Success: s.success,
			Failed:  s.failed,
		}
		for _, p := range s.peers {
			if p.hp != 0 {
				row.Capable++
			}
			if filter != "" {
				info := PeerInfo{IP: m.mask(p.addr.Addr()), Client: p.client, Transport: p.kind, Direction: p.direction, PEX: p.pex != 0, Holepunch: p.hp != 0}
				if !m.cfg.Web.MaskPeerIPs {
					info.Port = p.addr.Port()
				}
				row.Peers = append(row.Peers, info)
			}
		}
		s.mu.Unlock()
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b SwarmInfo) int { return b.Last.Compare(a.Last) })
	return out
}

type Record struct {
	IP     string    `json:"ip"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

func (m *Manager) Bans() []Record {
	out := []Record{}
	for _, b := range m.guard.Bans() {
		out = append(out, Record{m.mask(b.IP), b.Reason, b.Until})
	}
	return out
}

func (m *Manager) Events() []Record {
	out := []Record{}
	for _, e := range m.guard.Events() {
		out = append(out, Record{m.mask(e.IP), e.Reason, e.Time})
	}
	slices.Reverse(out)
	return out
}

func (m *Manager) Overview() map[string]any {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	l := m.cfg.Limits
	m.mu.Lock()
	var peers, utp, hp, inbound int
	for _, s := range m.swarms {
		s.mu.Lock()
		peers += len(s.peers)
		for _, p := range s.peers {
			if p.hp != 0 {
				hp++
			}
			if p.kind == "utp" {
				utp++
			}
			if p.direction == "inbound" {
				inbound++
			}
		}
		s.mu.Unlock()
	}
	n, conns := len(m.swarms), m.inbound+m.outbound
	m.mu.Unlock()
	return map[string]any{
		"uptime_seconds": int64(time.Since(m.started).Seconds()), "port": m.cfg.Server.AdvertisedPort(), "encryption": "plaintext_only",
		"swarms": n, "peers": peers, "tcp": peers - utp, "utp": utp, "inbound": inbound, "outbound": peers - inbound, "holepunch": hp,
		"connections": conns, "max_connections": l.MaxConnections, "max_swarms": l.MaxSwarms, "dials": len(m.dials), "max_dials": l.MaxConcurrentDials,
		"heap_mb": float64(mem.HeapAlloc) / (1 << 20), "max_memory_mb": l.MaxMemoryMB, "goroutines": runtime.NumGoroutine(),
		"bans": len(m.guard.Bans()), "totals": m.stats.Totals(), "dht_nodes": m.discovery.Nodes(), "trackers": m.discovery.Status(),
		"dht_enabled": m.cfg.Discovery.DHT.Enabled, "tracker_enabled": m.cfg.Discovery.Tracker.Enabled,
	}
}

func (m *Manager) Previous() map[string]any {
	if m.previous.At.IsZero() {
		return nil
	}
	return map[string]any{"at": m.previous.At, "overview": m.previous.Overview, "swarms": m.previous.Swarms}
}

func (m *Manager) retention() time.Duration {
	return time.Duration(m.cfg.Storage.EventRetentionHours) * time.Hour
}

func (m *Manager) restore(ctx context.Context) error {
	snap, err := m.storage.Load(ctx)
	if err != nil {
		return err
	}
	m.stats.Restore(snap.Totals)
	m.guard.RestoreEvents(snap.Events)
	m.guard.Clean(m.retention())
	snap.Events = nil
	m.previous = snap
	return m.syncBans(ctx)
}

func (m *Manager) syncBans(ctx context.Context) error {
	bans, err := m.storage.SyncBans(ctx, m.guard.Bans())
	if err != nil {
		return err
	}
	m.guard.Merge(bans)
	m.stats.Bans.Set(float64(len(m.guard.Bans())))
	return nil
}

func (m *Manager) save(ctx context.Context) error {
	overview, err := json.Marshal(m.Overview())
	if err != nil {
		return err
	}
	swarms, err := json.Marshal(m.Swarms(""))
	if err != nil {
		return err
	}
	return m.storage.Save(ctx, store.Snapshot{At: time.Now(), Overview: overview, Swarms: swarms, Events: m.guard.Events(), Totals: m.stats.Totals()})
}
