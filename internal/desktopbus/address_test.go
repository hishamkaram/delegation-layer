package desktopbus

import (
	"strings"
	"testing"
)

func TestAddressRequiresOneExplicitLocalTransport(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"unix:path=/run/user/1000/bus", "/run/user/1000/bus"},
		{"unix:path=/tmp/space%20bus,guid=0123456789abcdef0123456789abcdef", "/tmp/space bus"},
		{"unix:abstract=private-name", "@private-name"},
	} {
		got, err := Address([]string{"DBUS_SESSION_BUS_ADDRESS=" + tc.raw})
		if err != nil || got != tc.want {
			t.Fatalf("local address %q: got%q err%v", tc.raw, got, err)
		}
	}
	for _, raw := range []string{"", "autolaunch:", "tcp:host=localhost,port=123", "unix:path=relative", "unix:path=/tmp/bus;unix:path=/other", "unix:path=/tmp/bus,path=/other", "unix:path=/tmp/bus,abstract=other", "unix:path=/tmp/bus,guid=bad", "unix:path=/tmp/%00bus", "unix:path=/tmp/%zz", "unix:abstract=" + strings.Repeat("a", 108)} {
		if _, err := Address([]string{"DBUS_SESSION_BUS_ADDRESS=" + raw}); err == nil {
			t.Fatalf("unsafe bus address accepted: %q", raw)
		}
	}
}
