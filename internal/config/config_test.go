package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLayers(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(file, []byte("server:\n  port: 5555\n  log_level: debug\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SWARMSHAKER_SERVER_PORT", "3333")
	t.Setenv("SWARMSHAKER_LIMITS_DIAL_TIMEOUT", "2s")
	t.Setenv("SWARMSHAKER_ANTI_ABUSE_IP_WHITELIST", "127.0.0.1/32, ::1/128")
	c, err := Load(file)
	if err != nil ||
		c.Server.Port != 3333 ||
		c.Server.LogLevel != "debug" ||
		!c.Server.EnableUTP ||
		len(c.AntiAbuse.IPWhitelist) != 2 ||
		c.Limits.DialTimeout != 2*time.Second {
		t.Fatal(err, c)
	}
}

func TestInvalid(t *testing.T) {
	for k, v := range map[string]string{"SERVER_PORT": "65536", "LIMITS_IP_RATE_LIMIT_IPV4_PREFIX": "0", "LIMITS_IP_RATE_LIMIT_IPV6_PREFIX": "129", "STORAGE_DRIVER": "unknown", "ANTI_ABUSE_INFOHASH_LIST": "aa", "ANTI_ABUSE_IP_BLACKLIST": "1", "PROTOCOL_HANDSHAKE_TIMEOUT": "-5s", "WEB_AUTH_MODE": "bearer"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv("SWARMSHAKER_"+k, v)
			if _, e := Load(""); e == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
}
