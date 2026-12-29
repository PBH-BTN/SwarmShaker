package transport

import (
	"net/netip"
	"testing"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

func TestLocalEndpoints(t *testing.T) {
	server := config.Server{
		ListenAddr: "0.0.0.0", Port: 51413,
		PublicIP: "198.51.100.2", PublicPort: 61000,
	}
	l := &Listeners{self: localEndpoints(server)}
	for addr, want := range map[string]bool{
		"127.0.0.1:51413":    true,
		"127.0.0.1:51414":    false,
		"198.51.100.2:61000": true,
		"198.51.100.3:61000": false,
	} {
		if l.IsSelf(netip.MustParseAddrPort(addr)) != want {
			t.Errorf("incorrect local match for %s", addr)
		}
	}
}
