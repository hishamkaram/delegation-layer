package runtimesession_test

import (
	"encoding/json"
	"strings"
	"testing"

	sessionhuman "github.com/hishamkaram/delegation-layer/internal/app/runtimesession/human"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimesession"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestRuntimeSessionWireAndHumanOutput(t *testing.T) {
	session := runtimesession.Project(pueue.RuntimeSession{State: pueue.RuntimeSessionRecorded, Session: macsession.Observation{Available: true, Attributes: 0x5020}}, nil)
	encoded, err := json.Marshal(controlresponse.Envelope{RuntimeSession: session})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"runtime_session":{"status":"non_gui","warnings":[{"code":"runtime_session_not_gui","reason_code":"runtime_started_outside_gui_session"`) {
		t.Fatalf("wire = %s", encoded)
	}
	omitted, err := json.Marshal(controlresponse.Envelope{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(omitted), "runtime_session") {
		t.Fatalf("absent advisory serialized: %s", omitted)
	}
	var output strings.Builder
	sessionhuman.WriteHuman(&output, session)
	if !strings.HasPrefix(output.String(), "runtime_session=non_gui\nruntime_session_warning code=runtime_session_not_gui") {
		t.Fatalf("human = %q", output.String())
	}
}
