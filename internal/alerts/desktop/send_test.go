package desktop

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/hishamkaram/delegation-layer/internal/alerts/notice"
	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestMain(m *testing.M) { os.Exit(goroutinecheck.Run(m)) }

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

// serveBus gives one client's connection to serve and returns the runtime
// directory where that client finds the bus.
func serveBus(t *testing.T, serve func(net.Conn) error) string {
	t.Helper()
	// A socket path must stay short, which t.TempDir does not promise.
	runtime, err := os.MkdirTemp("", "delegate-bus-")
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(runtime, "bus"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		done <- errors.Join(serve(conn), conn.Close())
	}()
	t.Cleanup(func() {
		// Closing the listener ends an Accept that no client reached. The
		// client ends the connection, so the bus itself always ends in error.
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
		if err := <-done; err == nil {
			t.Error("the bus ended before its client")
		}
		if err := os.RemoveAll(runtime); err != nil {
			t.Error(err)
		}
	})
	return runtime
}

// fakeBus signs its client in, then answers Notify as told.
type fakeBus struct {
	runtime string
	notify  func(call *dbus.Message) *dbus.Message
	body    []any
}

func newFakeBus(t *testing.T, notify func(*dbus.Message) *dbus.Message) *fakeBus {
	t.Helper()
	bus := &fakeBus{notify: notify}
	bus.runtime = serveBus(t, bus.serve)
	return bus
}

func (b *fakeBus) serve(conn net.Conn) error {
	in := bufio.NewReader(conn)
	for {
		line, readErr := in.ReadString('\n')
		if readErr != nil {
			return readErr
		}
		reply := "REJECTED EXTERNAL\r\n"
		switch command := strings.TrimSpace(strings.TrimPrefix(line, "\x00")); {
		case command == "AUTH EXTERNAL":
			reply = "DATA\r\n"
		case strings.HasPrefix(command, "DATA"):
			reply = "OK " + strings.Repeat("0", 32) + "\r\n"
		case strings.HasPrefix(command, "NEGOTIATE"):
			reply = "ERROR\r\n"
		case command == "BEGIN":
			return b.answer(conn, in)
		}
		if _, err := conn.Write([]byte(reply)); err != nil {
			return err
		}
	}
}

func (b *fakeBus) answer(conn net.Conn, in *bufio.Reader) error {
	for {
		call, err := dbus.DecodeMessage(in)
		if err != nil {
			return err
		}
		reply := result(call, ":1.1")
		if member, ok := call.Headers[dbus.FieldMember].Value().(string); ok && member == "Notify" {
			b.body = call.Body
			reply = b.notify(call)
		}
		if reply == nil {
			continue
		}
		if err = reply.EncodeTo(conn, binary.LittleEndian); err != nil {
			return err
		}
	}
}

func result(call *dbus.Message, value any) *dbus.Message {
	return &dbus.Message{Type: dbus.TypeMethodReply, Body: []any{value}, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldReplySerial: dbus.MakeVariant(call.Serial()), dbus.FieldSignature: dbus.MakeVariant(dbus.SignatureOf(value)),
	}}
}

func refusal(name string) func(*dbus.Message) *dbus.Message {
	return func(call *dbus.Message) *dbus.Message {
		return &dbus.Message{Type: dbus.TypeError, Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldReplySerial: dbus.MakeVariant(call.Serial()), dbus.FieldErrorName: dbus.MakeVariant(name),
		}}
	}
}

func testNotice(t *testing.T) notice.Notice {
	t.Helper()
	message, err := notice.New(strings.Repeat("a", 32), "codex:exec", alertrecord.Question{Ordinal: 1, RequestID: strings.Repeat("b", 32), Number: 1}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func TestBusAnswerDecidesTheState(t *testing.T) {
	for name, tc := range map[string]struct {
		notify func(*dbus.Message) *dbus.Message
		want   alertrecord.State
	}{
		"accepted":          {notify: func(call *dbus.Message) *dbus.Message { return result(call, uint32(7)) }, want: alertrecord.Accepted},
		"refused":           {notify: refusal("org.freedesktop.DBus.Error.LimitsExceeded"), want: alertrecord.Failed},
		"no desktop":        {notify: refusal("org.freedesktop.DBus.Error.ServiceUnknown"), want: alertrecord.Unavailable},
		"desktop went away": {notify: refusal("org.freedesktop.DBus.Error.NoReply"), want: alertrecord.Uncertain},
	} {
		t.Run(name, func(t *testing.T) {
			bus, message := newFakeBus(t, tc.notify), testNotice(t)
			state, err := Sender{Environment: []string{"XDG_RUNTIME_DIR=" + bus.runtime}}.notify(t.Context(), message)
			if err != nil || state != tc.want {
				t.Fatalf("state %q, error %v; want %q", state, err, tc.want)
			}
			want := []any{"Delegate", uint32(0), "", notice.Title, message.Body(time.Local), []string{}, map[string]dbus.Variant{}, int32(-1)}
			if !reflect.DeepEqual(bus.body, want) {
				t.Fatalf("desktop received %v, want %v", bus.body, want)
			}
		})
	}
}

func TestSilentDesktopEndsAtTheLimitOrWithTheTask(t *testing.T) {
	for name, tc := range map[string]struct {
		end  func(limit *deadlinefixture.ControllableDeadlineContext, endTask func())
		want alertrecord.State
	}{
		"limit":     {want: alertrecord.TimedOut, end: func(limit *deadlinefixture.ControllableDeadlineContext, _ func()) { limit.Expire() }},
		"task ends": {want: alertrecord.Uncertain, end: func(_ *deadlinefixture.ControllableDeadlineContext, endTask func()) { endTask() }},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), hanglimit.Duration)
			defer cancel()
			bus := newFakeBus(t, func(*dbus.Message) *dbus.Message {
				tc.end(ctx, cancel)
				return nil
			})
			endsWhileBlocked(t, ctx, bus.runtime, tc.want)
		})
	}
}

// endsWhileBlocked sends an alert to a bus that ends ctx once the alert waits
// for it. An alert that ends earlier proves nothing about that wait.
func endsWhileBlocked(t *testing.T, ctx context.Context, runtime string, want alertrecord.State) {
	t.Helper()
	state, err := Sender{Environment: []string{"XDG_RUNTIME_DIR=" + runtime}}.notify(ctx, testNotice(t))
	if ctx.Err() == nil {
		t.Fatalf("state %q, error %v before the alert waited for the bus", state, err)
	}
	if err != nil || state != want {
		t.Fatalf("state %q, error %v; want %q", state, err, want)
	}
}

func TestSocketDeadlineBeforeTheContextTimerIsStillTheLimit(t *testing.T) {
	expired := &net.OpError{Op: "read", Net: "unix", Err: os.ErrDeadlineExceeded}
	if state := notified(t.Context(), expired); state != alertrecord.TimedOut {
		t.Fatalf("state = %q, want %q", state, alertrecord.TimedOut)
	}
}

func TestBusThatNeverAnswersEndsAtTheLimit(t *testing.T) {
	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), hanglimit.Duration)
	defer cancel()
	runtime := serveBus(t, func(conn net.Conn) error {
		in := bufio.NewReader(conn)
		if _, err := in.ReadString('\n'); err != nil {
			return err
		}
		ctx.Expire()
		_, err := in.ReadString('\n')
		return err
	})
	endsWhileBlocked(t, ctx, runtime, alertrecord.TimedOut)
}

func TestHostWithoutABusIsUnavailable(t *testing.T) {
	for _, environment := range [][]string{nil, {"XDG_RUNTIME_DIR=" + t.TempDir()}, {"DBUS_SESSION_BUS_ADDRESS=tcp:host=example"}} {
		state, err := Sender{Environment: environment}.notify(t.Context(), testNotice(t))
		if err != nil || state != alertrecord.Unavailable {
			t.Errorf("environment %s: state %q, error %v", fmt.Sprint(environment), state, err)
		}
	}
}
