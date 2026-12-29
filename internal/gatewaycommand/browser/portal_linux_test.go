//go:build linux

package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	commandreceipt "github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/pathsearch"
)

type privatePortalFixture struct {
	directory string
	address   string
	ctx       context.Context
	cancel    context.CancelFunc
	command   *exec.Cmd
	done      chan struct{}
	waitErr   error
	server    *portalConnection
	foreign   *portalConnection
	portal    *portalFixture
}

func newPrivatePortalFixture(t *testing.T, mode string) *privatePortalFixture {
	t.Helper()
	directory, err := os.MkdirTemp("", "delegate-portal-")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	f := &privatePortalFixture{directory: directory, address: filepath.Join(directory, "bus"), ctx: ctx, cancel: cancel}
	t.Cleanup(func() { f.close(t) })
	configuration := filepath.Join(directory, "bus.conf")
	xml := fmt.Sprintf(`<busconfig><type>session</type><listen>unix:path=%s</listen><auth>EXTERNAL</auth><policy context="default"><allow own="*"/><allow send_destination="*"/><allow receive_sender="*"/></policy></busconfig>`, f.address)
	if err = os.WriteFile(configuration, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := pathsearch.LookPath("dbus-daemon", os.Environ())
	if err != nil {
		t.Fatalf("private protocol fixture requires installed dbus-daemon: %v", err)
	}
	f.command = exec.Command(executable, "--nofork", "--config-file", configuration)
	f.command.Env = []string{"PATH=/usr/bin:/bin"}
	f.command.Dir = directory
	owner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f.done = make(chan struct{})
	// The public owner API reports verified deadline teardown. Explicit early
	// cancellation is deliberately not interpreted as fixture closure proof.
	// testing.T cancels its Context before Cleanup. This bounded owner deadline
	// must survive that transition so cleanup observes Native's expiry proof.
	// The broker always runs until this deadline, which must stay below the time
	// that close allows for the join.
	brokerContext, brokerCancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	go func() {
		defer brokerCancel()
		f.waitErr = isolatedcmd.RunNullOutput(brokerContext, owner, f.command)
		close(f.done)
	}()
	waitPrivateBus(t, f)
	f.server, err = connectPortal(ctx, f.address)
	if err != nil {
		t.Fatal(err)
	}
	f.foreign, err = connectPortal(ctx, f.address)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := f.server.conn.RequestName(portalName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("private portal name: %v %v", reply, err)
	}
	f.portal = &portalFixture{connection: f.server.conn, foreign: f.foreign.conn, mode: mode}
	if err = f.server.conn.Export(f.portal, portalObject, "org.freedesktop.portal.OpenURI"); err != nil {
		t.Fatal(err)
	}
	return f
}

// waitPrivateBus waits until the bus accepts a connection. The socket file
// alone is not readiness: bind creates it before the daemon calls listen, and
// a connect in that window is refused.
func waitPrivateBus(t *testing.T, f *privatePortalFixture) {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if connection, err := (&net.Dialer{}).DialContext(f.ctx, "unix", f.address); err == nil {
			if err = connection.Close(); err != nil {
				t.Fatalf("private bus readiness probe close: %v", err)
			}
			return
		}
		select {
		case <-f.ctx.Done():
			t.Fatal("private bus startup deadline")
		case <-f.done:
			t.Fatal("private bus exited before readiness")
		case <-ticker.C:
		}
	}
}

func (f *privatePortalFixture) close(t *testing.T) {
	t.Helper()
	defer f.cancel()
	var cleanup error
	for _, connection := range []*portalConnection{f.foreign, f.server} {
		if connection != nil {
			cleanup = errors.Join(cleanup, connection.close(f.ctx))
		}
	}
	if f.done != nil {
		select {
		case <-f.done:
		case <-time.After(35 * time.Second):
			t.Errorf("private broker join unconfirmed; retained %s", f.directory)
			return
		}
		if f.waitErr != nil && !commandreceipt.TimedOut(f.waitErr) {
			cleanup = errors.Join(cleanup, f.waitErr)
		}
	}
	if cleanup != nil {
		t.Errorf("private portal connection cleanup failed: %v; retained %s", cleanup, f.directory)
		return
	}
	if err := os.RemoveAll(f.directory); err != nil {
		t.Error(err)
	}
}

type portalFixture struct {
	connection *dbus.Conn
	foreign    *dbus.Conn
	mode       string
	mu         sync.Mutex
	uri        string
	closed     atomic.Int32
	requested  func()
}

func (p *portalFixture) OpenURI(sender dbus.Sender, parent, uri string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	value, supplied := options["handle_token"]
	token, valid := value.Value().(string)
	if !supplied || !valid || parent != "" {
		return "", dbus.MakeFailedError(errors.New("invalid portal request"))
	}
	p.mu.Lock()
	p.uri = uri
	requested := p.requested
	p.mu.Unlock()
	if requested != nil {
		requested()
	}
	name := strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_")
	handle := dbus.ObjectPath(requestPrefix + name + "/" + token)
	if err := p.connection.Export(&portalRequestFixture{closed: &p.closed}, handle, requestResponse); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	if p.mode != "missing-response" {
		if err := p.emit(handle); err != nil {
			return "", dbus.MakeFailedError(err)
		}
	}
	if p.mode == "wrong-handle" {
		return dbus.ObjectPath(string(handle) + "/foreign"), nil
	}
	return handle, nil
}

func (p *portalFixture) emit(path dbus.ObjectPath) error {
	connection := p.connection
	var code any = uint32(0)
	switch p.mode {
	case "wrong-sender":
		connection = p.foreign
	case "wrong-path":
		path = "/foreign/request"
	case "wrong-body":
		code = "not-a-response-code"
	case "cancelled":
		code = uint32(1)
	}
	// Intentionally emit BEFORE the method reply to protect subscribe ordering.
	return connection.Emit(path, responseSignal, code, map[string]dbus.Variant{})
}

type portalRequestFixture struct{ closed *atomic.Int32 }

func (p *portalRequestFixture) Close() *dbus.Error { p.closed.Add(1); return nil }

func TestPrivatePortalRequiresAuthenticatedExactResponse(t *testing.T) {
	for _, mode := range []string{"success", "missing-response", "wrong-sender", "wrong-path", "wrong-body", "wrong-handle", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			f := newPrivatePortalFixture(t, mode)
			ctx, cancel := context.WithTimeout(f.ctx, 3*time.Second)
			defer cancel()
			if mode == "missing-response" || mode == "wrong-sender" || mode == "wrong-path" {
				// These modes never answer. Wait only after the request arrived,
				// long enough for a foreign signal to be accepted by mistake.
				f.portal.mu.Lock()
				f.portal.requested = func() { time.AfterFunc(200*time.Millisecond, cancel) }
				f.portal.mu.Unlock()
			}
			environment := []string{"DBUS_SESSION_BUS_ADDRESS=unix:path=" + dbus.EscapeBusAddressValue(f.address)}
			before := os.Environ()
			err := openPortal(ctx, environment, "https://issuer.example/activate")
			if (err == nil) != (mode == "success") {
				t.Fatalf("portal %s: %v", mode, err)
			}
			if !reflect.DeepEqual(before, os.Environ()) {
				t.Fatal("portal activation mutated process environment")
			}
			f.portal.mu.Lock()
			uri := f.portal.uri
			f.portal.mu.Unlock()
			if uri != "https://issuer.example/activate" {
				t.Fatalf("unexpected URI: %q", uri)
			}
			if (mode == "wrong-body" || mode == "wrong-handle") && f.portal.closed.Load() != 1 {
				t.Fatal("failed owned request was not closed before connection cleanup")
			}
		})
	}
}
