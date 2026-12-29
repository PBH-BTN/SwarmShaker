package transport

import (
	"net"
	"os"
	"sync"
	"time"
)

type packet struct {
	data []byte
	addr net.Addr
}

type channelConn struct {
	net.PacketConn
	queue       chan packet
	closed      chan struct{}
	once        sync.Once
	mu          sync.Mutex
	changed     chan struct{}
	read, write time.Time
}

// split owns the socket until both logical connections have closed. A slow
// protocol drops packets instead of stalling the other one.
func split(pc net.PacketConn) (net.PacketConn, net.PacketConn) {
	makeConn := func() *channelConn {
		return &channelConn{PacketConn: pc, queue: make(chan packet, 256), closed: make(chan struct{}), changed: make(chan struct{})}
	}
	u, d := makeConn(), makeConn()
	go func() { <-u.closed; <-d.closed; pc.Close() }()
	go func() {
		defer u.Close()
		defer d.Close()
		b := make([]byte, 65536)
		for {
			n, addr, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			if n == 0 {
				continue
			}
			var dst *channelConn
			switch {
			case b[0] == 'd':
				dst = d
			case n >= 20 && b[0]&15 == 1 && b[0]>>4 <= 4:
				dst = u
			default:
				continue
			}
			if len(dst.queue) == cap(dst.queue) {
				continue
			}
			select {
			case <-dst.closed:
				continue
			default:
			}
			dst.queue <- packet{append([]byte(nil), b[:n]...), addr}
		}
	}()
	return u, d
}

func (c *channelConn) Close() error { c.once.Do(func() { close(c.closed) }); return nil }
func (c *channelConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		c.mu.Lock()
		deadline, changed := c.read, c.changed
		c.mu.Unlock()
		var timeout <-chan time.Time
		if !deadline.IsZero() {
			if !time.Now().Before(deadline) {
				return 0, nil, os.ErrDeadlineExceeded
			}
			timeout = time.After(time.Until(deadline))
		}
		select {
		case <-c.closed:
			return 0, nil, net.ErrClosed
		case <-changed:
			continue
		case <-timeout:
			return 0, nil, os.ErrDeadlineExceeded
		case p := <-c.queue:
			return copy(b, p.data), p.addr, nil
		}
	}
}

func (c *channelConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	select {
	case <-c.closed:
		return 0, net.ErrClosed
	default:
	}
	c.mu.Lock()
	deadline := c.write
	c.mu.Unlock()
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return 0, os.ErrDeadlineExceeded
	}
	return c.PacketConn.WriteTo(b, addr)
}

func (c *channelConn) SetDeadline(t time.Time) error {
	c.SetReadDeadline(t)
	return c.SetWriteDeadline(t)
}

func (c *channelConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read = t
	close(c.changed)
	c.changed = make(chan struct{})
	return nil
}

func (c *channelConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.write = t
	return nil
}
