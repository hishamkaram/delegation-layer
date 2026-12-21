package runtimesession

import (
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
		{"gui daemon", pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded, Session: gui}, nil, GUI, false},
		{"ssh daemon", pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded, Session: ssh}, nil, NonGUI, true},
		{"recorded unavailable sample", pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded}, nil, Unknown, false},
		{"daemon from older release", pueue.RuntimeSession{State: pueue.RuntimeSessionUnrecorded}, nil, Unknown, false},
		{"no daemon", pueue.RuntimeSession{State: pueue.RuntimeSessionAbsent}, nil, Absent, false},
		{"observation failed", pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded, Session: gui}, errors.New("unverified"), Unknown, false},
	}
	for _, tc := range cases {
		got := Project(tc.observed, tc.err)
		if got == nil || got.Status != tc.status || (len(got.Warnings) != 0) != tc.warned {
			t.Fatalf("%s: got %+v, want status %s warned %t", tc.name, got, tc.status, tc.warned)
		}
		if tc.warned && (got.Warnings[0].Code != NotGUI || !strings.Contains(got.Warnings[0].Message, "macos-login-session")) {
			t.Fatalf("%s: warning %+v", tc.name, got.Warnings[0])
		}
	}
}
