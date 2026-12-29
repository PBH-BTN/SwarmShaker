package store

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/PBH-BTN/SwarmShaker/internal/abuse"
	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

type redisStore struct {
	*redis.Client
	bansKey     string
	snapshotKey string
}

func openRedis(ctx context.Context, c config.Redis) (Store, error) {
	r := redis.NewClient(&redis.Options{Addr: c.Addr, Username: c.Username, Password: c.Password, DB: c.DB, DialTimeout: c.DialTimeout, ContextTimeoutEnabled: true})
	if err := r.Ping(ctx).Err(); err != nil {
		r.Close()
		return nil, err
	}
	// Keep the legacy key for single-instance deployments. A node's local
	// counters and event history must not replace another node's snapshot.
	key := c.KeyPrefix + "snapshot"
	if c.InstanceID != "" {
		key += ":" + c.InstanceID
	}
	return redisStore{Client: r, bansKey: c.KeyPrefix + "bans", snapshotKey: key}, nil
}

func (r redisStore) Load(ctx context.Context) (Snapshot, error) {
	var s Snapshot
	data, err := r.Get(ctx, r.snapshotKey).Bytes()
	if err == redis.Nil {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	return s, err
}

func (r redisStore) Save(ctx context.Context, s Snapshot) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return r.Set(ctx, r.snapshotKey, b, 0).Err()
}

func (r redisStore) SyncBans(ctx context.Context, local []abuse.Ban) ([]abuse.Ban, error) {
	key := r.bansKey
	p := r.TxPipeline()
	for _, ban := range local {
		b, e := json.Marshal(ban)
		if e != nil {
			return nil, e
		}
		p.ZAdd(ctx, key, redis.Z{Member: b, Score: float64(ban.Until.UnixMilli())})
	}
	p.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(time.Now().UnixMilli(), 10))
	result := p.ZRange(ctx, key, 0, -1)
	if _, e := p.Exec(ctx); e != nil {
		return nil, e
	}
	var out []abuse.Ban
	for _, raw := range result.Val() {
		var b abuse.Ban
		if e := json.Unmarshal([]byte(raw), &b); e != nil {
			return nil, e
		}
		out = append(out, b)
	}
	return out, nil
}
