package wiretest

import (
	"net"
	"sync"
	"time"
)

type HistoryConn struct {
	net.Conn
	mu        sync.Mutex
	deadlines []time.Time
}

func (c *HistoryConn) SetDeadline(deadline time.Time) error {
	if !deadline.IsZero() {
		c.mu.Lock()
		c.deadlines = append(c.deadlines, deadline)
		c.mu.Unlock()
	}
	return c.Conn.SetDeadline(deadline)
}

func (c *HistoryConn) Snapshot() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Time(nil), c.deadlines...)
}
