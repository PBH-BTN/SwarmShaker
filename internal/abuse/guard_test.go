package abuse

import (
	"net/netip"
	"testing"
	"time"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

func TestSharedPrefix(t *testing.T) {
	for _, row := range [][3]string{{"8.8.8.1", "8.8.8.15", "8.8.8.16"}, {"2606:4700:abcd:1200::1", "2606:4700:abcd:12ff::2", "2606:4700:abcd:1300::1"}} {
		c := config.Defaults()
		c.Limits.MaxConnectionsPerIP = 1
		g := New(c, nil)
		a, b, d := netip.MustParseAddr(row[0]), netip.MustParseAddr(row[1]), netip.MustParseAddr(row[2])
		if !g.Open(a, true) || g.Open(b, true) || !g.Open(d, true) || g.Create(a) != "" {
			t.Fatal(row)
		}
		g.Close(a)
		if !g.Open(b, true) || g.Create(b) != "rejected_cooldown" {
			t.Fatal("bypassed cooldown")
		}
	}
	c := config.Defaults()
	c.Limits.IPRateLimitIPv4Prefix = 32
	c.Limits.MaxConnectionsPerIP = 1
	g := New(c, nil)
	if !g.Open(netip.MustParseAddr("8.8.8.1"), true) || !g.Open(netip.MustParseAddr("8.8.8.2"), true) {
		t.Fatal("custom prefix")
	}
}

func TestPolicyAndBan(t *testing.T) {
	c := config.Defaults()
	g := New(c, nil)
	for _, s := range []string{"127.0.0.1", "::1", "::ffff:10.0.0.1", "100.64.0.1", "169.254.169.254", "fc00::1", "2001:db8::1", "192.0.2.1", "224.0.0.1", "240.0.0.1"} {
		if g.Safe(netip.MustParseAddr(s)) {
			t.Fatal(s)
		}
	}
	ip := netip.MustParseAddr("8.8.8.8")
	now := time.Now()
	g.now = func() time.Time { return now }
	g.Strike(ip, "piece", 95)
	now = now.Add(time.Minute)
	if g.Strike(ip, "piece", 5) || !g.Strike(ip, "piece", 5) || g.Open(ip, true) {
		t.Fatal("decay or ban")
	}
	now = now.Add(11 * time.Minute)
	if g.Banned(ip) || !g.Strike(ip, "piece", 100) || g.Bans()[0].Duration != 20*time.Minute {
		t.Fatal("backoff")
	}
}
