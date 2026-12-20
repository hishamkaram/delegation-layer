package wiretest

import (
	"net"
	"sync"
	"time"
)

type DeadlineConn struct {
	net.Conn
	First chan time.Time
	once  sync.Once
}

func (c *DeadlineConn) recordDeadline(deadline time.Time) {
	c.once.Do(func() { c.First <- deadline })
}

func (c *DeadlineConn) SetDeadline(deadline time.Time) error {
	c.recordDeadline(deadline)
	return c.Conn.SetDeadline(deadline)
}

func (c *DeadlineConn) SetReadDeadline(deadline time.Time) error {
	c.recordDeadline(deadline)
	return c.Conn.SetReadDeadline(deadline)
}
