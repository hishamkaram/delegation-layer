// Package desktop shows an alert on the desktop of the current user. It knows
// only whether the system took the alert, never whether a person saw it.
package desktop

import (
	"context"
	"errors"
	"os"
	"runtime"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/hishamkaram/delegation-layer/internal/alerts/notice"
	"github.com/hishamkaram/delegation-layer/internal/alerts/program"
	"github.com/hishamkaram/delegation-layer/internal/callback"
	"github.com/hishamkaram/delegation-layer/internal/desktopbus"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
)

const (
	scriptTimeout = 10 * time.Second
	busTimeout    = 5 * time.Second

	scriptProgram = "/usr/bin/osascript"
	// showBanner takes the words as arguments, so no word becomes script.
	showBanner = `on run argv
	display notification (item 2 of argv) with title (item 1 of argv)
end run`

	notifications     = "org.freedesktop.Notifications"
	notificationsPath = dbus.ObjectPath("/org/freedesktop/Notifications")
	// defaultExpiry lets the desktop decide how long the alert stays.
	defaultExpiry = int32(-1)
)

// Sender finds the desktop through Environment. Program runs the macOS tool.
type Sender struct {
	Program     program.Runner
	Environment []string
}

// Send returns Unavailable when this host has no desktop to show it on.
func (s Sender) Send(ctx context.Context, message notice.Notice) (alertrecord.State, error) {
	switch runtime.GOOS {
	case "darwin":
		return s.banner(ctx, message)
	case "linux":
		return s.notify(ctx, message)
	default:
		return alertrecord.Unavailable, nil
	}
}

func (s Sender) banner(ctx context.Context, message notice.Notice) (alertrecord.State, error) {
	if macsession.Current().Status() == macsession.StatusNonGUI {
		return alertrecord.Unavailable, nil
	}
	return s.Program.Alert(ctx, callback.Command{Executable: scriptProgram, Args: []string{"-e", showBanner, notice.Title, message.Body(time.Local)}, Timeout: scriptTimeout})
}

func (s Sender) notify(ctx context.Context, message notice.Notice) (state alertrecord.State, resultErr error) {
	address, err := desktopbus.UserAddress(s.Environment)
	if err != nil {
		return alertrecord.Unavailable, nil
	}
	ctx, cancel := context.WithTimeout(ctx, busTimeout)
	defer cancel()
	bus, err := desktopbus.Connect(ctx, address, nil)
	if expired(ctx, err) {
		return alertrecord.TimedOut, nil
	}
	if err != nil {
		return alertrecord.Unavailable, nil
	}
	var id uint32
	call := bus.Conn.Object(notifications, notificationsPath).CallWithContext(ctx, notifications+".Notify", 0,
		"Delegate", uint32(0), "", notice.Title, message.Body(time.Local), []string{}, map[string]dbus.Variant{}, defaultExpiry)
	state = notified(ctx, call.Store(&id))
	if closeErr := bus.Close(); closeErr != nil && ctx.Err() == nil {
		return state, errors.New("desktop bus did not close cleanly")
	}
	return state, nil
}

// notified tells a refusal from a lost answer: only a reply proves a refusal.
func notified(ctx context.Context, err error) alertrecord.State {
	var reply dbus.Error
	switch {
	case err == nil:
		return alertrecord.Accepted
	case errors.As(err, &reply):
		switch reply.Name {
		case "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.NameHasNoOwner":
			return alertrecord.Unavailable
		case "org.freedesktop.DBus.Error.NoReply":
			return alertrecord.Uncertain
		}
		return alertrecord.Failed
	case expired(ctx, err):
		return alertrecord.TimedOut
	}
	return alertrecord.Uncertain
}

// expired reports a failure caused by the limit. The socket and ctx share one
// deadline, and either can report it first.
func expired(ctx context.Context, err error) bool {
	return err != nil && (errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded))
}
