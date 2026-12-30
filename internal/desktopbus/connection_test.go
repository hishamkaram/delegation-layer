package desktopbus

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestMain(m *testing.M) { os.Exit(goroutinecheck.Run(m)) }

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

func TestAuthenticationCancellationJoinsRawSocket(t *testing.T) {
	f := newStalledAuthentication(t)
	started := time.Now()
	client, err := Connect(f.ctx, f.listener.Addr().String(), nil)
	if client != nil {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if err == nil || client != nil {
		t.Fatal("stalled authentication was accepted")
	}
	if waited := time.Since(started); waited >= hanglimit.Duration {
		t.Fatalf("only the deadline ended a cancelled authentication, after %s", waited)
	}
}

type stalledAuthentication struct {
	directory string
	listener  net.Listener
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	err       error
}

func newStalledAuthentication(t *testing.T) *stalledAuthentication {
	t.Helper()
	directory, err := os.MkdirTemp("", "delegate-bus-stall-")
	if err != nil {
		t.Fatal(err)
	}
	// The socket ends by itself at this deadline, after the limit its test allows a cancellation.
	ctx, cancel := context.WithTimeout(t.Context(), 2*hanglimit.Duration)
	f := &stalledAuthentication{directory: directory, ctx: ctx, cancel: cancel}
	t.Cleanup(func() { f.close(t) })
	f.listener, err = net.Listen("unix", filepath.Join(directory, "bus"))
	if err != nil {
		t.Fatal(err)
	}
	f.done = make(chan struct{})
	go func() {
		f.err = f.run()
		close(f.done)
	}()
	return f
}

func (f *stalledAuthentication) run() (result error) {
	peer, err := f.listener.Accept()
	if err != nil {
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		return err
	}
	defer func() { result = errors.Join(result, peer.Close()) }()
	deadline, bounded := f.ctx.Deadline()
	if !bounded {
		return errors.New("private peer requires a deadline")
	}
	if err = peer.SetDeadline(deadline); err != nil {
		return err
	}
	var first [1]byte
	if _, err = io.ReadFull(peer, first[:]); err != nil {
		return err
	}
	f.cancel()
	for {
		if _, err = peer.Read(first[:]); err != nil {
			if errors.Is(err, io.EOF) || f.ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}

func (f *stalledAuthentication) close(t *testing.T) {
	t.Helper()
	f.cancel()
	if f.listener != nil {
		if err := f.listener.Close(); err != nil {
			t.Error(err)
		}
	}
	if f.done != nil {
		select {
		case <-f.done:
			if f.err != nil {
				t.Errorf("stalled peer cleanup failed: %v; retained %s", f.err, f.directory)
				return
			}
		case <-time.After(hanglimit.Duration):
			t.Errorf("stalled peer join unconfirmed; retained %s", f.directory)
			return
		}
	}
	if err := os.RemoveAll(f.directory); err != nil {
		t.Error(err)
	}
}

type observedWrite struct {
	net.Conn
	started chan struct{}
	once    sync.Once
}

func (c *observedWrite) Write(data []byte) (int, error) {
	c.once.Do(func() { close(c.started) })
	return c.Conn.Write(data)
}

func TestCancellationBreaksBlockedGodbusOutputLock(t *testing.T) {
	// The connection ends by itself at this deadline, after the limit its test allows a cancellation.
	ctx, cancel := context.WithTimeout(t.Context(), 2*hanglimit.Duration)
	local, peer := net.Pipe()
	observed := &observedWrite{Conn: local, started: make(chan struct{})}
	client, err := configure(ctx, observed, nil)
	if err != nil {
		cancel()
		if peerErr := peer.Close(); peerErr != nil {
			t.Error(peerErr)
		}
		t.Fatal(err)
	}
	done := make(chan struct{})
	var callErr error
	t.Cleanup(func() {
		cancel()
		if peerErr := peer.Close(); peerErr != nil {
			t.Error(peerErr)
		}
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		select {
		case <-done:
		case <-time.After(hanglimit.Duration):
			t.Error("blocked D-Bus writer join unconfirmed")
		}
	})
	go func() {
		callErr = client.Conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.Hello", 0).Err
		close(done)
	}()
	select {
	case <-observed.started:
	case <-time.After(hanglimit.Duration):
		t.Fatal("writer did not reach transport")
	}
	cancel()
	select {
	case <-done:
		if callErr == nil {
			t.Fatal("blocked write was accepted")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("cancellation could not break D-Bus output lock")
	}
}
