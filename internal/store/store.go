// Package store persists administrative state off the peer I/O path.
package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/PBH-BTN/SwarmShaker/internal/abuse"
	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

type Snapshot struct {
	At       time.Time         `json:"at"`
	Overview json.RawMessage   `json:"overview"`
	Swarms   json.RawMessage   `json:"swarms"`
	Events   []abuse.Event     `json:"events"`
	Totals   map[string]uint64 `json:"totals"`
}

type Store interface {
	Load(context.Context) (Snapshot, error)
	Save(context.Context, Snapshot) error
	SyncBans(context.Context, []abuse.Ban) ([]abuse.Ban, error)
	Close() error
}

func Open(ctx context.Context, c config.Storage) (Store, error) {
	if c.Driver == "redis" {
		return openRedis(ctx, c.Redis)
	}
	return openSQLite(ctx, c.SQLite)
}
