package browser

import (
	"slices"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestBrowserActivationHasNoShellSpawnFallback(t *testing.T) {
	uri := "https://issuer.example/activate"
	executable, args, err := command("darwin", uri)
	if err != nil || executable != "/usr/bin/open" || !slices.Equal(args, []string{uri}) {
		t.Fatalf("unexpected LaunchServices request: %q %v %v", executable, args, err)
	}
	for _, platform := range []string{"linux", "windows"} {
		if executable, args, err = command(platform, uri); err == nil || executable != "" || len(args) != 0 {
			t.Fatalf("unsupported platform gained process fallback: %q %v", executable, args)
		}
	}
	if _, _, err = command("darwin", "file:///private"); err == nil {
		t.Fatal("unverified scheme accepted")
	}
}

func TestPortalSignalInboxFiltersAndStaysBounded(t *testing.T) {
	s := newPortalSignals()
	s.selectRequest(":1.7", "/expected")
	for _, signal := range []*dbus.Signal{
		{Sender: ":1.8", Path: "/expected", Name: responseSignal},
		{Sender: ":1.7", Path: "/other", Name: responseSignal},
		{Sender: ":1.7", Path: "/expected", Name: "other.Response"},
	} {
		s.DeliverSignal("", "", signal)
	}
	if len(s.response) != 0 {
		t.Fatal("foreign signal entered response inbox")
	}
	for range 1000 {
		s.DeliverSignal("", "", &dbus.Signal{Sender: ":1.7", Path: "/expected", Name: responseSignal})
	}
	if len(s.response) != 1 {
		t.Fatal("response inbox is not bounded to the first response")
	}
	s.Terminate()
	s.Terminate()
	s.DeliverSignal("", "", &dbus.Signal{Sender: ":1.7", Path: "/expected", Name: responseSignal})
}

func TestPortalResponseRequiresTypedSuccess(t *testing.T) {
	for _, body := range [][]any{nil, {uint32(0)}, {"0", map[string]dbus.Variant{}}, {uint32(0), "wrong"}, {uint32(3), map[string]dbus.Variant{}}, {uint32(1), map[string]dbus.Variant{}}, {uint32(2), map[string]dbus.Variant{}}} {
		if _, err := responseResult(&dbus.Signal{Body: body}); err == nil {
			t.Fatalf("invalid or cancelled response accepted: %#v", body)
		}
	}
	if complete, err := responseResult(&dbus.Signal{Body: []any{uint32(0), map[string]dbus.Variant{}}}); err != nil || !complete {
		t.Fatalf("typed successful response rejected: %v", err)
	}
}
