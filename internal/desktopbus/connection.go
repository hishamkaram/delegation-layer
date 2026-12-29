// Package desktopbus connects to the desktop session bus of the current user
// with one deadline over the whole connection.
package desktopbus

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"sync"

	"github.com/godbus/dbus/v5"
)

var errUnbounded = errors.New("desktop bus connection requires a deadline")

// Connection is an authenticated bus connection. Close must follow it.
type Connection struct {
	Conn       *dbus.Conn
	socket     *socket
	stopCancel func() bool
	cancelDone chan struct{}
	cancelErr  error
}

// Connect ends with ctx, whose deadline also bounds every later read and write.
// A nil handler drops signals.
func Connect(ctx context.Context, address string, signals dbus.SignalHandler) (*Connection, error) {
	if ctx == nil {
		return nil, errUnbounded
	}
	if _, bounded := ctx.Deadline(); !bounded {
		return nil, errUnbounded
	}
	raw, err := (&net.Dialer{}).DialContext(ctx, "unix", address)
	if err != nil {
		return nil, err
	}
	client, err := configure(ctx, raw, signals)
	if err != nil {
		return nil, err
	}
	if err = client.Conn.Auth([]dbus.Auth{dbus.AuthExternal(strconv.Itoa(os.Geteuid()))}); err == nil {
		err = client.Conn.Hello()
	}
	if err != nil {
		return nil, errors.Join(err, client.Close())
	}
	return client, nil
}

func configure(ctx context.Context, raw net.Conn, signals dbus.SignalHandler) (*Connection, error) {
	deadline, bounded := ctx.Deadline()
	if !bounded {
		return nil, errors.Join(errUnbounded, raw.Close())
	}
	owned := &socket{Conn: raw}
	if err := owned.SetDeadline(deadline); err != nil {
		return nil, errors.Join(err, owned.Close())
	}
	if signals == nil {
		signals = noSignals{}
	}
	conn, err := dbus.NewConn(owned, dbus.WithContext(ctx), dbus.WithSignalHandler(signals))
	if err != nil {
		return nil, errors.Join(err, owned.Close())
	}
	client := &Connection{Conn: conn, socket: owned, cancelDone: make(chan struct{})}
	client.stopCancel = context.AfterFunc(ctx, func() {
		// Close caches its error; owner cleanup joins it after this callback.
		client.cancelErr = owned.Close()
		close(client.cancelDone)
	})
	return client, nil
}

// Close joins the cancellation callback, so nothing outlives it.
func (c *Connection) Close() error {
	// Raw close precedes Conn.Close: godbus holds its output lock across writes.
	// Closing only Conn while a write stalls can otherwise deadlock cleanup.
	rawErr := c.socket.Close()
	connErr := c.Conn.Close()
	if !c.stopCancel() {
		<-c.cancelDone
	}
	return errors.Join(rawErr, connErr, c.cancelErr)
}

type socket struct {
	net.Conn
	once sync.Once
	err  error
}

func (s *socket) Close() error {
	s.once.Do(func() { s.err = s.Conn.Close() })
	return s.err
}

// noSignals replaces the godbus default, which starts a goroutine per signal.
type noSignals struct{}

func (noSignals) DeliverSignal(string, string, *dbus.Signal) {}
