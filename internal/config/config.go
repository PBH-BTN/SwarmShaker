package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	root "github.com/PBH-BTN/SwarmShaker"
)

func (s Server) AdvertisedPort() int {
	if s.PublicPort != 0 {
		return s.PublicPort
	}
	return s.Port
}

func Defaults() Config {
	var c Config
	if err := decode(strings.NewReader(root.DefaultYAML), &c); err != nil {
		panic(err)
	}
	return c
}

func decode(r io.Reader, c *Config) error {
	d := yaml.NewDecoder(r)
	d.KnownFields(true)
	if err := d.Decode(c); err != nil && err != io.EOF {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("expected one YAML document")
	}
	return nil
}

// Load uses defaults only when no file was requested.
func Load(path string) (Config, error) {
	c := Defaults()
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return c, err
		}
		defer f.Close()
		if err = decode(f, &c); err != nil {
			return c, err
		}
	}
	err := walk(reflect.ValueOf(&c).Elem(), "", func(path string, v reflect.Value) error {
		key := "SWARMSHAKER_" + strings.ToUpper(strings.ReplaceAll(path, ".", "_"))
		s, ok := os.LookupEnv(key)
		if !ok {
			return nil
		}
		var err error
		switch v.Interface().(type) {
		case string:
			v.SetString(s)
		case []string:
			var list []string
			if s != "" {
				list = strings.Split(s, ",")
				for i := range list {
					list[i] = strings.TrimSpace(list[i])
				}
			}
			v.Set(reflect.ValueOf(list))
		case time.Duration:
			var d time.Duration
			d, err = time.ParseDuration(s)
			v.SetInt(int64(d))
		case int:
			var n int
			n, err = strconv.Atoi(s)
			v.SetInt(int64(n))
		case bool:
			var b bool
			b, err = strconv.ParseBool(s)
			v.SetBool(b)
		case float64:
			var f float64
			f, err = strconv.ParseFloat(s, 64)
			v.SetFloat(f)
		}
		if err != nil {
			return fmt.Errorf("invalid value for %s: %w", key, err)
		}
		return nil
	})
	if err != nil {
		return c, err
	}
	return c, c.Validate()
}

func walk(v reflect.Value, prefix string, visit func(string, reflect.Value) error) error {
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		path := prefix + v.Type().Field(i).Tag.Get("yaml")
		var err error
		if f.Kind() == reflect.Struct {
			err = walk(f, path+".", visit)
		} else {
			err = visit(path, f)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func validAddr(s string, requireHost bool) bool {
	h, p, e := net.SplitHostPort(s)
	n, err := strconv.Atoi(p)
	return e == nil && (!requireHost || h != "") && err == nil && n > 0 && n <= 65535
}

func (c Config) Validate() error {
	if err := walk(reflect.ValueOf(c), "", func(path string, v reflect.Value) error {
		switch n := v.Interface().(type) {
		case time.Duration:
			if n <= 0 {
				return fmt.Errorf("%s must be positive", path)
			}
		case int:
			zero := slices.Contains([]string{
				"server.public_port", "limits.max_memory_mb", "storage.redis.db",
				"storage.sqlite.busy_timeout_ms", "anti_abuse.score.decay_per_min",
			}, path) ||
				strings.HasPrefix(path, "anti_abuse.score.points.")
			if n < 0 || (!zero && n == 0) {
				return fmt.Errorf("invalid %s", path)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s, p, l, d, a, st := c.Server, c.Protocol, c.Limits, c.Discovery, c.AntiAbuse, c.Storage
	if !s.EnableTCP && !s.EnableUTP {
		return errors.New("enable TCP or uTP")
	}
	if s.Port > 65535 || s.PublicPort > 65535 || d.DHT.Port > 65535 {
		return errors.New("port out of range")
	}
	if d.DHT.Enabled && !s.MuxUDP && s.EnableUTP && d.DHT.Port == s.Port {
		return errors.New("dedicated DHT port conflicts with uTP")
	}
	addr, e := netip.ParseAddr(s.ListenAddr)
	if e != nil || (!s.EnableIPv6 && !addr.Unmap().Is4()) {
		return errors.New("invalid server.listen_addr")
	}
	if s.PublicIP != "" {
		ip, e := netip.ParseAddr(s.PublicIP)
		if e != nil || !ip.IsGlobalUnicast() || (!s.EnableIPv6 && !ip.Unmap().Is4()) {
			return errors.New("invalid server.public_ip")
		}
	}
	if len(s.PeerIDPrefix) != 9 || len(s.ClientName) == 0 || len(s.ClientName) > 255 {
		return errors.New("expected a 9-byte peer_id_prefix and 1-255 byte client_name")
	}
	if !slices.Contains([]string{"debug", "info", "warn", "error"}, s.LogLevel) || (s.LogFormat != "json" && s.LogFormat != "text") {
		return errors.New("invalid logging configuration")
	}
	if p.Encryption.Mode != "plaintext_only" || (!p.PEX.Enabled && !p.Holepunch.Enabled) {
		return errors.New("v1 requires plaintext_only and at least one extension")
	}
	if p.PEX.MaxAddedPerMsg > 50 ||
		p.PEX.MaxDroppedPerMsg > 50 ||
		p.MaxMessageSizeBytes > 16<<20 ||
		p.MaxMessageSizeBytes < 256 ||
		p.ReadBufferBytes > 1<<20 ||
		p.WriteBufferBytes > 1<<20 {
		return errors.New("invalid protocol limits")
	}
	if l.IPRateLimitIPv4Prefix > 32 || l.IPRateLimitIPv6Prefix > 128 {
		return errors.New("invalid IP rate limit prefix")
	}
	if !a.StrictSwarmIsolation {
		return errors.New("strict_swarm_isolation must remain enabled")
	}
	if a.Score.BackoffMultiplier < 1 ||
		math.IsNaN(a.Score.BackoffMultiplier) ||
		math.IsInf(a.Score.BackoffMultiplier, 0) ||
		a.Score.InitialBanDuration > a.Score.MaxBanDuration {
		return errors.New("invalid ban backoff")
	}
	for _, list := range [][]string{a.IPBlacklist, a.IPWhitelist, a.AllowPrivateCIDRs} {
		for _, v := range list {
			if _, e := netip.ParsePrefix(v); e != nil {
				return e
			}
		}
	}
	if a.InfoHashMode != "blacklist" && a.InfoHashMode != "whitelist" {
		return errors.New("invalid infohash_mode")
	}
	for _, v := range a.InfoHashList {
		if b, e := hex.DecodeString(v); e != nil || len(b) != 20 {
			return errors.New("expected 40 hex digits for info_hash")
		}
	}
	for _, v := range d.DHT.BootstrapNodes {
		if !validAddr(v, true) {
			return fmt.Errorf("invalid DHT bootstrap address %q", v)
		}
	}
	for _, v := range d.Tracker.DefaultTrackers {
		u, e := url.Parse(v)
		if e != nil ||
			u.Hostname() == "" ||
			!slices.Contains([]string{"http", "https", "udp"}, u.Scheme) ||
			((u.Scheme == "udp" || u.Port() != "") && !validAddr(u.Host, true)) {
			return errors.New("invalid tracker URL")
		}
	}
	if st.Driver != "sqlite" && st.Driver != "redis" ||
		st.Driver == "sqlite" && st.SQLite.Path == "" ||
		st.Driver == "redis" && !validAddr(st.Redis.Addr, true) ||
		st.EventRetentionHours > 2562047 {
		return errors.New("invalid storage configuration")
	}
	auth := c.Web.Auth
	if c.Web.Enabled && (!validAddr(c.Web.ListenAddr, false) ||
		!(auth.Mode == "none" ||
			auth.Mode == "basic" && auth.Username != "" && auth.Password != "" ||
			auth.Mode == "bearer" && auth.BearerToken != "")) {
		return errors.New("invalid web address or credentials")
	}
	if c.Metrics.Enabled && (!validAddr(c.Metrics.ListenAddr, false) ||
		!strings.HasPrefix(c.Metrics.Path, "/") ||
		strings.ContainsAny(c.Metrics.Path, " ?#{}\r\n")) {
		return errors.New("invalid metrics configuration")
	}
	return nil
}
