package discovery

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"

	"github.com/PBH-BTN/SwarmShaker/internal/protocol"
)

type response struct {
	Interval    int64  `bencode:"interval"`
	Minimum     int64  `bencode:"min interval"`
	MinInterval int64  `bencode:"min_interval"`
	Failure     string `bencode:"failure reason"`
	Peers       any    `bencode:"peers"`
	Peers6      []byte `bencode:"peers6"`
}

func seconds(n int64) time.Duration {
	return time.Duration(max(0, min(n, int64((1<<63-1)/time.Second)))) * time.Second
}

func (e *Engine) requestHTTP(ctx context.Context, u url.URL, h protocol.Hash, started bool) ([]protocol.Peer, time.Duration, error) {
	c := e.cfg.Discovery.Tracker
	q := u.Query()
	q.Set("info_hash", string(h[:]))
	q.Set("peer_id", string(e.id[:]))
	q.Set("port", strconv.Itoa(e.cfg.Server.AdvertisedPort()))
	q.Set("uploaded", "0")
	q.Set("downloaded", "0")
	q.Set("left", "1")
	q.Set("compact", "1")
	q.Set("numwant", strconv.Itoa(c.MaxPeersPerResponse))
	if started {
		q.Set("event", "started")
	} else {
		q.Del("event")
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", e.cfg.Server.ClientName)
	res, err := e.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, 0, fmt.Errorf("tracker HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil {
		return nil, 0, err
	}
	if len(b) > 1<<20 {
		return nil, 0, protocol.ErrTooLarge
	}
	var r response
	if err = protocol.DecodeDictionary(b, &r); err != nil {
		return nil, 0, err
	}
	if r.Failure != "" {
		return nil, 0, errors.New("tracker rejected announce")
	}
	var out []protocol.Peer
	switch peers := r.Peers.(type) {
	case string:
		out, err = protocol.CompactPeers([]byte(peers), nil, false, c.MaxPeersPerResponse)
		if err != nil {
			return nil, 0, err
		}
	case []any:
		for _, entry := range peers {
			m, _ := entry.(map[string]any)
			host, _ := m["ip"].(string)
			p, _ := m["port"].(int64)
			ip, err := netip.ParseAddr(host)
			if err != nil || p <= 0 || p > 65535 {
				continue
			}
			out = append(out, protocol.Peer{Addr: netip.AddrPortFrom(ip.Unmap(), uint16(p))})
			if len(out) >= c.MaxPeersPerResponse {
				break
			}
		}
	case nil:
		if r.Peers6 == nil {
			return nil, 0, protocol.ErrInvalid
		}
	default:
		return nil, 0, protocol.ErrInvalid
	}
	more, err := protocol.CompactPeers(r.Peers6, nil, true, c.MaxPeersPerResponse-len(out))
	interval := seconds(r.Interval)
	if interval == 0 {
		interval = c.DefaultInterval
	}
	return append(out, more...), max(interval, seconds(r.Minimum), seconds(r.MinInterval)), err
}

var be = binary.BigEndian

func exchange(c net.Conn, msg []byte, minLen int) ([]byte, error) {
	if _, err := rand.Read(msg[12:16]); err != nil {
		return nil, err
	}
	if _, err := c.Write(msg); err != nil {
		return nil, err
	}
	buf := make([]byte, 65536)
	n, err := c.Read(buf)
	if err != nil {
		return nil, err
	}
	if n < minLen || be.Uint32(buf) != be.Uint32(msg[8:]) || be.Uint32(buf[4:]) != be.Uint32(msg[12:]) {
		return nil, protocol.ErrInvalid
	}
	return buf[:n], nil
}

func (e *Engine) requestUDP(ctx context.Context, u url.URL, h protocol.Hash, started bool) ([]protocol.Peer, time.Duration, error) {
	c, err := e.dial(ctx, "udp", u.Host)
	if err != nil {
		return nil, 0, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if t, ok := ctx.Deadline(); ok {
		c.SetDeadline(t)
	}
	var req [98]byte
	be.PutUint64(req[:], 0x41727101980)
	r, err := exchange(c, req[:16], 16)
	if err != nil {
		return nil, 0, err
	}
	copy(req[:8], r[8:16])
	be.PutUint32(req[8:], 1)
	copy(req[16:36], h[:])
	copy(req[36:56], e.id[:])
	be.PutUint64(req[64:], 1)
	if started {
		be.PutUint32(req[80:], 2)
	}
	if _, err = rand.Read(req[88:92]); err != nil {
		return nil, 0, err
	}
	limit := e.cfg.Discovery.Tracker.MaxPeersPerResponse
	be.PutUint32(req[92:], uint32(limit))
	be.PutUint16(req[96:], uint16(e.cfg.Server.AdvertisedPort()))
	r, err = exchange(c, req[:], 20)
	if err != nil {
		return nil, 0, err
	}
	v6 := c.RemoteAddr().(*net.UDPAddr).IP.To4() == nil
	peers, err := protocol.CompactPeers(r[20:], nil, v6, limit)
	return peers, seconds(int64(be.Uint32(r[8:]))), err
}
