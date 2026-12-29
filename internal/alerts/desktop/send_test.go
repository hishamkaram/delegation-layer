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
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
)

func TestMain(m *testing.M) { os.Exit(goroutinecheck.Run(m)) }

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

// fakeBus serves one client: it signs it in, then answers Notify as told.
type fakeBus struct {
	runtime string
	notify  func(call *dbus.Message) *dbus.Message
	body    []any
	done    chan error
}

func newFakeBus(t *testing.T, notify func(*dbus.Message) *dbus.Message) *fakeBus {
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
	bus := &fakeBus{runtime: runtime, notify: notify, done: make(chan error, 1)}
	go func() { bus.done <- bus.serve(listener) }()
	t.Cleanup(func() {
		// Closing the listener ends an Accept that no client reached. The
		// client ends the connection, so the bus itself always ends in error.
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
		if err := <-bus.done; err == nil {
			t.Error("the bus ended before its client")
		}
		if err := os.RemoveAll(runtime); err != nil {
			t.Error(err)
		}
	})
	return bus
}

func (b *fakeBus) serve(listener net.Listener) (resultErr error) {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, conn.Close()) }()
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
		if _, err = conn.Write([]byte(reply)); err != nil {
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
	silent := func(*dbus.Message) *dbus.Message { return nil }
	for name, tc := range map[string]struct {
		context func(context.Context) (context.Context, context.CancelFunc)
		want    alertrecord.State
	}{
		"limit": {want: alertrecord.TimedOut, context: func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, 200*time.Millisecond)
		}},
		"task ends": {want: alertrecord.Uncertain, context: func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithCancel(ctx)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := tc.context(t.Context())
			defer cancel()
			bus := newFakeBus(t, func(call *dbus.Message) *dbus.Message {
				if tc.want == alertrecord.Uncertain {
					cancel()
				}
				return silent(call)
			})
			state, err := Sender{Environment: []string{"XDG_RUNTIME_DIR=" + bus.runtime}}.notify(ctx, testNotice(t))
			if err != nil || state != tc.want {
				t.Fatalf("state %q, error %v; want %q", state, err, tc.want)
			}
		})
	}
}

func TestSocketDeadlineBeforeTheContextTimerIsStillTheLimit(t *testing.T) {
	expired := &net.OpError{Op: "read", Net: "unix", Err: os.ErrDeadlineExceeded}
	if state := notified(t.Context(), expired); state != alertrecord.TimedOut {
		t.Fatalf("state = %q, want %q", state, alertrecord.TimedOut)
	}
}

func TestBusThatNeverAnswersEndsAtTheLimit(t *testing.T) {
	runtime, err := os.MkdirTemp("", "delegate-bus-")
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(runtime, "bus"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := errors.Join(listener.Close(), os.RemoveAll(runtime)); err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if state, err := (Sender{Environment: []string{"XDG_RUNTIME_DIR=" + runtime}}).notify(ctx, testNotice(t)); err != nil || state != alertrecord.TimedOut {
		t.Fatalf("state %q, error %v; want %q", state, err, alertrecord.TimedOut)
	}
}

func TestHostWithoutABusIsUnavailable(t *testing.T) {
	for _, environment := range [][]string{nil, {"XDG_RUNTIME_DIR=" + t.TempDir()}, {"DBUS_SESSION_BUS_ADDRESS=tcp:host=example"}} {
		state, err := Sender{Environment: environment}.notify(t.Context(), testNotice(t))
		if err != nil || state != alertrecord.Unavailable {
			t.Errorf("environment %s: state %q, error %v", fmt.Sprint(environment), state, err)
		}
	}
}
