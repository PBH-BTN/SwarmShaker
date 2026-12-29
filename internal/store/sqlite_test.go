package store

import (
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/PBH-BTN/SwarmShaker/internal/abuse"
	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

func TestReopen(t *testing.T) {
	c := config.Defaults().Storage
	c.SQLite.Path = filepath.Join(t.TempDir(), "data", "test.db")
	ctx := t.Context()
	s, e := Open(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	var mode string
	if e = s.(sqlite).QueryRow("pragma journal_mode").Scan(&mode); e != nil || mode != "wal" {
		t.Fatal(mode, e)
	}
	b := abuse.Ban{IP: netip.MustParseAddr("1.2.3.4"), Until: time.Now().Add(time.Hour)}
	if _, e = s.SyncBans(ctx, []abuse.Ban{b}); e != nil {
		t.Fatal(e)
	}
	if e = s.Save(ctx, Snapshot{Totals: map[string]uint64{"success": 1}}); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s, e = Open(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	bans, e := s.SyncBans(ctx, nil)
	if e != nil || len(bans) != 1 || bans[0].IP != b.IP {
		t.Fatal(bans, e)
	}
	snap, e := s.Load(ctx)
	if e != nil || snap.Totals["success"] != 1 {
		t.Fatal(snap, e)
	}
}
