package goapp

import (
	"net"
	"sync"
	"time"
)

// drainListener tracks accepted connections so shutdown can end the ones
// waiting for a request.
//
// fasthttp's graceful shutdown closes connections that are idle after a
// request, but waits for any connection that was accepted and has not sent
// one yet (browsers, load balancers and Go's HTTP client open such spare
// connections). Without a read timeout that wait never ends. drain sets an
// immediate read deadline on every connection: one blocked waiting for a
// request fails its read and closes, while a request already in a handler
// is unaffected, because fasthttp has read it fully and only writes the
// response from then on.
type drainListener struct {
	net.Listener

	mu       sync.Mutex
	conns    map[*trackedConn]struct{}
	draining bool
}

func newDrainListener(ln net.Listener) *drainListener {
	return &drainListener{Listener: ln, conns: make(map[*trackedConn]struct{})}
}

func (l *drainListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	tc := &trackedConn{Conn: c, l: l}
	l.mu.Lock()
	l.conns[tc] = struct{}{}
	draining := l.draining
	l.mu.Unlock()
	if draining {
		_ = c.SetReadDeadline(time.Now())
	}
	return tc, nil
}

func (l *drainListener) drain() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.draining = true
	now := time.Now()
	for c := range l.conns {
		_ = c.Conn.SetReadDeadline(now) // the raw conn: c's method takes l.mu
	}
}

type trackedConn struct {
	net.Conn
	l    *drainListener
	once sync.Once
}

func (c *trackedConn) Close() error {
	c.once.Do(func() {
		c.l.mu.Lock()
		delete(c.l.conns, c)
		c.l.mu.Unlock()
	})
	return c.Conn.Close()
}

// SetReadDeadline ignores later deadlines once draining, so fasthttp
// resetting its own deadline can't undo the drain.
func (c *trackedConn) SetReadDeadline(t time.Time) error {
	c.l.mu.Lock()
	draining := c.l.draining
	c.l.mu.Unlock()
	if draining && (t.IsZero() || t.After(time.Now())) {
		return nil
	}
	return c.Conn.SetReadDeadline(t)
}

func (c *trackedConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.Conn.SetWriteDeadline(t)
}
