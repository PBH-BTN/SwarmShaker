// Package metrics keeps one set of cumulative counters for the API,
// persistence and the independent Prometheus registry.
package metrics

import (
	"maps"
	"net/http"
	"strings"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metrics struct {
	mu                  sync.RWMutex
	totals              map[string]uint64
	counters            map[string]*prometheus.CounterVec
	Registry            *prometheus.Registry
	Swarms, Bans, Nodes prometheus.Gauge
	Peers               *prometheus.GaugeVec
	PerSwarm            *prometheus.GaugeVec
}

func New(labels bool) *Metrics {
	r := prometheus.NewRegistry()
	m := &Metrics{Registry: r, totals: map[string]uint64{}, counters: map[string]*prometheus.CounterVec{}}
	r.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	for name, keys := range map[string][]string{
		"swarms": {"result"}, "connections": {"transport", "direction", "result"},
		"holepunch_relays": {"result"}, "pex_messages": {"direction", "result"}, "dht_announces": {"result"},
		"tracker_announces": {"tracker", "result"}, "abuse_events": {"type"}, "dropped_data_messages": {"type"}, "store_errors": {"op"},
	} {
		v := prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "swarmshaker", Name: name + "_total", Help: "Total " + strings.ReplaceAll(name, "_", " ") + "."}, keys)
		r.MustRegister(v)
		m.counters[name] = v
	}
	gauge := func(name string) prometheus.Gauge {
		g := prometheus.NewGauge(prometheus.GaugeOpts{Namespace: "swarmshaker", Name: name, Help: "Current " + strings.ReplaceAll(name, "_", " ") + "."})
		r.MustRegister(g)
		return g
	}
	m.Swarms = gauge("swarms_active")
	m.Bans = gauge("banned_ips_active")
	m.Nodes = gauge("dht_nodes")
	m.Peers = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "swarmshaker_peers_active", Help: "Online peers by negotiated capabilities."}, []string{"transport", "direction", "holepunch"})
	r.MustRegister(m.Peers)
	if labels {
		m.PerSwarm = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "swarmshaker_swarm_peers", Help: "Online peers per active swarm."}, []string{"info_hash"})
		r.MustRegister(m.PerSwarm)
	}
	return m
}

func (m *Metrics) Inc(name string, labels ...string) {
	m.counters[name].WithLabelValues(labels...).Inc()
	key := name + "/" + strings.Join(labels, "/")
	m.mu.Lock()
	m.totals[key]++
	m.mu.Unlock()
}

func (m *Metrics) Totals() map[string]uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return maps.Clone(m.totals)
}

func (m *Metrics) Restore(totals map[string]uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, v := range totals {
		parts := strings.Split(k, "/")
		cv := m.counters[parts[0]]
		if cv == nil {
			continue
		}
		if c, e := cv.GetMetricWithLabelValues(parts[1:]...); e == nil {
			c.Add(float64(v))
			m.totals[k] = v
		}
	}
}

func (m *Metrics) Handler(path string) http.Handler {
	h := promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}
