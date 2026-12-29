package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"github.com/PBH-BTN/SwarmShaker/internal/abuse"
	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

type sqlite struct{ *sql.DB }

func openSQLite(ctx context.Context, c config.SQLite) (Store, error) {
	path, err := filepath.Abs(c.Path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if path[0] != '/' {
		path = "/" + path
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: fmt.Sprintf("_pragma=busy_timeout(%d)&_pragma=synchronous(NORMAL)", c.BusyTimeoutMS)}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(c.MaxOpenConns)
	mode := "DELETE"
	if c.WAL {
		mode = "WAL"
	}
	_, err = db.ExecContext(ctx, "PRAGMA journal_mode="+mode+`;
 CREATE TABLE IF NOT EXISTS bans(ip TEXT PRIMARY KEY, expiry INTEGER NOT NULL, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS snapshot(id INTEGER PRIMARY KEY, body BLOB NOT NULL);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return sqlite{db}, nil
}

func (s sqlite) Load(ctx context.Context) (Snapshot, error) {
	var b []byte
	var state Snapshot
	err := s.QueryRowContext(ctx, "SELECT body FROM snapshot WHERE id=1").Scan(&b)
	if err == sql.ErrNoRows {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(b, &state)
	return state, err
}

func (s sqlite) Save(ctx context.Context, state Snapshot) error {
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = s.ExecContext(ctx, "INSERT OR REPLACE INTO snapshot VALUES(1,?)", b)
	return err
}

func (s sqlite) SyncBans(ctx context.Context, local []abuse.Ban) ([]abuse.Ban, error) {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, ban := range local {
		b, e := json.Marshal(ban)
		if e != nil {
			return nil, e
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO bans VALUES(?,?,?) ON CONFLICT(ip) DO UPDATE SET
 expiry=excluded.expiry,body=excluded.body WHERE excluded.expiry>bans.expiry`, ban.IP.String(), ban.Until.UnixMilli(), b)
		if e != nil {
			return nil, e
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM bans WHERE expiry<=?", time.Now().UnixMilli()); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT body FROM bans")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []abuse.Ban
	for rows.Next() {
		var b []byte
		var ban abuse.Ban
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &ban); err != nil {
			return nil, err
		}
		out = append(out, ban)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
