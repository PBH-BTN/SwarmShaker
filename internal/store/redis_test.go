package store

import (
	"crypto/rand"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/PBH-BTN/SwarmShaker/internal/abuse"
	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

// TestRedisInstances is opt-in. It only touches a new, random key prefix.
func TestRedisInstances(t *testing.T) {
	addr := os.Getenv("SWARMSHAKER_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set SWARMSHAKER_TEST_REDIS_ADDR to run against Redis")
	}
	ctx := t.Context()
	c := config.Defaults().Storage.Redis
	c.Addr = addr
	c.KeyPrefix = "swarmshaker-test:" + rand.Text() + ":"
	open := func(id string) redisStore {
		t.Helper()
		c.InstanceID = id
		db, err := openRedis(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return db.(redisStore)
	}
	first := open("")
	defer first.Close()
	second := open("second")
	defer second.Close()
	defer func() {
		if err := first.Del(ctx, first.snapshotKey, second.snapshotKey, first.bansKey).Err(); err != nil {
			t.Error(err)
		}
	}()
	if first.snapshotKey != c.KeyPrefix+"snapshot" {
		t.Fatal("legacy key changed")
	}
	for i, r := range []redisStore{first, second} {
		if err := r.Save(ctx, Snapshot{Totals: map[string]uint64{"accepted": uint64(i + 1)}}); err != nil {
			t.Fatal(err)
		}
	}
	for i, r := range []redisStore{first, second} {
		got, err := r.Load(ctx)
		if err != nil || got.Totals["accepted"] != uint64(i+1) {
			t.Fatalf("snapshot %d: %v %v", i, got.Totals, err)
		}
	}
	ban := abuse.Ban{IP: netip.MustParseAddr("192.0.2.1"), Until: time.Now().Add(time.Minute)}
	expired := abuse.Ban{IP: netip.MustParseAddr("192.0.2.2"), Until: time.Now().Add(-time.Minute)}
	if _, err := first.SyncBans(ctx, []abuse.Ban{ban, expired}); err != nil {
		t.Fatal(err)
	}
	got, err := second.SyncBans(ctx, nil)
	if err != nil || len(got) != 1 || got[0].IP != ban.IP {
		t.Fatalf("shared active bans: %v %v", got, err)
	}
}
