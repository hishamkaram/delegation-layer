package app

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestProjectRuntimeSessionWarnsOnlyForRecordedNonGUIDaemon(t *testing.T) {
	gui := macsession.Observation{Available: true, SessionID: 100002, Attributes: 0x2030}
	ssh := macsession.Observation{Available: true, SessionID: 101257, Attributes: 0x5020}
	cases := []struct {
		name     string
		observed pueue.RuntimeSession
		err      error
		status   string
		warned   bool
	}{
		{"gui daemon", pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded, Session: gui}, nil, RuntimeSessionGUI, false},
		{"ssh daemon", pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded, Session: ssh}, nil, RuntimeSessionNonGUI, true},
		{"recorded unavailable sample", pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded}, nil, RuntimeSessionUnknown, false},
		{"daemon from older release", pueue.RuntimeSession{State: pueue.RuntimeSessionUnrecorded}, nil, RuntimeSessionUnknown, false},
		{"no daemon", pueue.RuntimeSession{State: pueue.RuntimeSessionAbsent}, nil, RuntimeSessionAbsent, false},
		{"observation failed", pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded, Session: gui}, errors.New("unverified"), RuntimeSessionUnknown, false},
	}
	for _, tc := range cases {
		got := projectRuntimeSession(tc.observed, tc.err)
		if got == nil || got.Status != tc.status || (len(got.Warnings) != 0) != tc.warned {
			t.Fatalf("%s: got %+v, want status %s warned %t", tc.name, got, tc.status, tc.warned)
		}
		if tc.warned && (got.Warnings[0].Code != RuntimeSessionNotGUI || !strings.Contains(got.Warnings[0].Message, "macos-login-session")) {
			t.Fatalf("%s: warning %+v", tc.name, got.Warnings[0])
		}
	}
}

func TestRuntimeSessionWireAndHumanOutput(t *testing.T) {
	session := projectRuntimeSession(pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded, Session: macsession.Observation{Available: true, Attributes: 0x5020}}, nil)
	encoded, err := json.Marshal(Response{RuntimeSession: session})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"runtime_session":{"status":"non_gui","warnings":[{"code":"runtime_session_not_gui","reason_code":"runtime_started_outside_gui_session"`) {
		t.Fatalf("wire = %s", encoded)
	}
	omitted, err := json.Marshal(Response{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(omitted), "runtime_session") {
		t.Fatalf("absent advisory serialized: %s", omitted)
	}
	var output strings.Builder
	writeHumanRuntimeSession(&output, session)
	if !strings.HasPrefix(output.String(), "runtime_session=non_gui\nruntime_session_warning code=runtime_session_not_gui") {
		t.Fatalf("human = %q", output.String())
	}
}
