package ownerframe_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestOwnerFramesMatchIndependentWireFixtures(t *testing.T) {
	request, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(strings.NewReader(wirefixture.OwnerWireRequestJSON)))
	if err != nil || request != wirefixture.OwnerRequestFixture() {
		t.Fatalf("request fixture: %v", err)
	}
	reply, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(strings.NewReader(wirefixture.OwnerWireReplyJSON)))
	if err != nil || reply != wirefixture.OwnerReplyFixture() {
		t.Fatalf("reply fixture: %v", err)
	}
	var output bytes.Buffer
	if err := ownerframe.WriteOwnerFrame(&output, wirefixture.OwnerRequestFixture()); err != nil {
		t.Fatal(err)
	}
	if output.String() != wirefixture.OwnerWireRequestJSON {
		t.Fatal("request canonical bytes changed")
	}
	output.Reset()
	if err := ownerframe.WriteOwnerFrame(&output, wirefixture.OwnerReplyFixture()); err != nil {
		t.Fatal(err)
	}
	if output.String() != wirefixture.OwnerWireReplyJSON {
		t.Fatal("reply canonical bytes changed")
	}
}

func TestOwnerRequestStrictRejectionsReturnZero(t *testing.T) {
	for _, replacement := range [][2]string{
		{`"protocol":4`, `"protocol":1`},
		{`"protocol":4,`, ``},
		{`"protocol":4`, `"Protocol":1`},
		{`"protocol":4`, `"protocol":4,"protocol":4`},
		{`"protocol":4`, `"protocol":4,"unknown":"sensitive"`},
		{`"client":{`, `"client":{"unknown":"sensitive",`},
		{`"pid":7`, `"pid":0`},
		{`"sequence":1`, `"sequence":0`},
		{`"epoch":"` + wirefixture.OwnerWireRoot + `"`, `"epoch":"invalid"`},
		{`"publication_sha256":"` + wirefixture.OwnerWireDigest + `"`, `"publication_sha256":"bad"`},
		{`"client":{"pid":7,"start_token":"fixture:7"}`, `"client":null`},
		{`"action":"status"`, `"action":"upgrade"`},
		{`"action":"status"`, `"action":"migrate-referenced"`},
		{`"action":"status"`, `"action":"status","migration":{}`},
		{`"action":"status"`, `"action":"status","migration":null`},
		{`"deadline":"2026-11-03T00:00:30Z"`, `"deadline":"2026-11-03T00:00:30+00:00"`},
		{`"deadline":"2026-11-03T00:00:30Z"`, `"deadline":"0001-01-01T00:00:00Z"`},
		{`"target":{"root":"","root_id":""}`, `"target":null`},
		{`"target":{"root":"","root_id":""}`, `"target":{"root":"relative","root_id":"bad"}`},
		{`"context":{"sha256":""}`, `"context":{"sha256":"` + wirefixture.OwnerWireDigest + `"}`},
	} {
		input := strings.Replace(wirefixture.OwnerWireRequestJSON, replacement[0], replacement[1], 1)
		got, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReaderSize(strings.NewReader(input), 17))
		if err == nil || !errors.Is(err, infraorigin.ErrIdentity) || errors.Is(err, task.ErrEvidenceFault) || got != (ownerframe.OwnerRequest{}) {
			t.Fatalf("strict rejection %q: zero=%t err=%v", replacement[0], got == (ownerframe.OwnerRequest{}), err)
		}
	}
}

func TestOwnerFramesRejectPreviousPreparationCodec(t *testing.T) {
	for _, wire := range []string{wirefixture.OwnerWireRequestJSON, wirefixture.OwnerWireReplyJSON} {
		previous := strings.Replace(wire, `"protocol":4`, `"protocol":3`, 1)
		previous = strings.TrimSuffix(strings.TrimSpace(previous), "}") + `,"migration":{"root_id":"","record_sha256":"","history_index":0}}` + "\n"
		decoded, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(strings.NewReader(previous)))
		if !errors.Is(err, infraprotocol.ErrOwnerIncompatible) || !errors.Is(err, infraorigin.ErrIdentity) || decoded != (ownerframe.OwnerRequest{}) {
			t.Fatalf("previous owner codec lost explicit incompatibility: %v", err)
		}
	}
}

func TestOwnerReplyRejectsRemovedMigrationFields(t *testing.T) {
	for _, extra := range []string{`"migration":{}`, `"migration_result":"completed"`} {
		wire := strings.TrimSuffix(strings.TrimSpace(wirefixture.OwnerWireReplyJSON), "}") + "," + extra + "}\n"
		reply, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(strings.NewReader(wire)))
		if !errors.Is(err, infraorigin.ErrIdentity) || reply != (ownerframe.OwnerReply{}) {
			t.Fatalf("removed migration reply field accepted: %v", err)
		}
	}
}

func TestOwnerFrameMalformedDiagnostics(t *testing.T) {
	for _, input := range []string{"null\n", "{\"sensitive-token\":}\n", strings.TrimSpace(wirefixture.OwnerWireRequestJSON) + " {}\n"} {
		got, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(strings.NewReader(input)))
		if err == nil || got != (ownerframe.OwnerRequest{}) || strings.Contains(err.Error(), "sensitive") || !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("malformed input: zero=%t err=%v", got == (ownerframe.OwnerRequest{}), err)
		}
	}
	_, syntaxErr := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(strings.NewReader("{\"sensitive-token\":}\n")))
	var syntax *json.SyntaxError
	if !errors.As(syntaxErr, &syntax) {
		t.Fatal("syntax cause lost")
	}
}

func TestOwnerFrameTransportReadFaults(t *testing.T) {
	for _, input := range []string{"", strings.TrimSuffix(wirefixture.OwnerWireRequestJSON, "\n"), "{\"protocol\":"} {
		got, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(strings.NewReader(input)))
		if !errors.Is(err, io.EOF) || errors.Is(err, infraorigin.ErrIdentity) || got != (ownerframe.OwnerRequest{}) {
			t.Fatalf("EOF lost: zero=%t err=%v", got == (ownerframe.OwnerRequest{}), err)
		}
		if input != "" && !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal("truncation cause lost")
		}
	}
	fault := errors.New("read interrupted")
	got, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(io.MultiReader(strings.NewReader("{"), ownerFaultReader{fault})))
	if !errors.Is(err, fault) || errors.Is(err, infraorigin.ErrIdentity) || got != (ownerframe.OwnerRequest{}) {
		t.Fatalf("read cause lost: %v", err)
	}
}

type ownerFaultReader struct{ err error }

func (r ownerFaultReader) Read([]byte) (int, error) { return 0, r.err }

type ownerTestWriter struct {
	short bool
	err   error
	calls int
}

func (w *ownerTestWriter) Write(data []byte) (int, error) {
	w.calls++
	if w.short {
		return len(data) - 1, w.err
	}
	return len(data), w.err
}

func TestOwnerFrameBoundsAndSeparateFrames(t *testing.T) {
	padded := strings.TrimSuffix(wirefixture.OwnerWireRequestJSON, "\n") + strings.Repeat(" ", controlrecord.MaxControlRecordSize-len(wirefixture.OwnerWireRequestJSON)) + "\n"
	got, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReaderSize(strings.NewReader(padded), 31))
	if err != nil || got != wirefixture.OwnerRequestFixture() {
		t.Fatalf("shared limit rejected: %v", err)
	}
	for _, input := range []string{padded[:len(padded)-1] + " \n", strings.Repeat("x", controlrecord.MaxControlRecordSize+1)} {
		got, readErr := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReaderSize(strings.NewReader(input), 31))
		if !errors.Is(readErr, controlrecord.ErrControlRecordTooBig) || got != (ownerframe.OwnerRequest{}) {
			t.Fatalf("oversize not refused: %v", readErr)
		}
	}
	reader := bufio.NewReader(strings.NewReader(wirefixture.OwnerWireRequestJSON + wirefixture.OwnerWireReplyJSON))
	first, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](reader)
	if err != nil || first != wirefixture.OwnerRequestFixture() {
		t.Fatal("first frame conflated")
	}
	second, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](reader)
	if err != nil || second != wirefixture.OwnerReplyFixture() {
		t.Fatal("second frame lost")
	}
}

func TestOwnerWriterChecksValidationAndShortWrites(t *testing.T) {
	fault := errors.New("write interrupted")
	for _, writer := range []*ownerTestWriter{{short: true}, {err: fault}} {
		err := ownerframe.WriteOwnerFrame(writer, wirefixture.OwnerRequestFixture())
		expected := fault
		if writer.short {
			expected = io.ErrShortWrite
		}
		if !errors.Is(err, expected) || errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("transport write misclassified or cause lost: %v", err)
		}
	}
	writer := &ownerTestWriter{}
	invalid := wirefixture.OwnerRequestFixture()
	invalid.Action = "unknown"
	if err := ownerframe.WriteOwnerFrame(writer, invalid); !errors.Is(err, infraorigin.ErrIdentity) || writer.calls != 0 {
		t.Fatal("invalid frame reached writer")
	}
}

func TestOwnerRequestActionSubjects(t *testing.T) {
	target := infraorigin.Record{Root: "/target", RootID: strings.Repeat("b", 32)}
	for _, tc := range []struct {
		name    string
		action  ownerframe.OwnerAction
		target  infraorigin.Record
		context infralaunch.LaunchContextReference
		valid   bool
	}{
		{name: "own", action: ownerframe.OwnerEnsureOwn, valid: true},
		{name: "other", action: ownerframe.OwnerEnsureOther, target: target, context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}, valid: true},
		{name: "other missing target", action: ownerframe.OwnerEnsureOther, context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}},
		{name: "other missing context", action: ownerframe.OwnerEnsureOther, target: target},
		{name: "other same owner", action: ownerframe.OwnerEnsureOther, target: infraorigin.Record{Root: "/target", RootID: wirefixture.OwnerWireRoot}, context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}},
		{name: "other malformed path", action: ownerframe.OwnerEnsureOther, target: infraorigin.Record{Root: "relative", RootID: target.RootID}, context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}},
		{name: "own selected context", action: ownerframe.OwnerEnsureOwn, context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}, valid: true},
		{name: "status nonzero target", action: ownerframe.OwnerStatus, target: target},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := wirefixture.OwnerRequestFixture()
			request.Action, request.Target, request.Context = tc.action, tc.target, tc.context
			var wire bytes.Buffer
			err := ownerframe.WriteOwnerFrame(&wire, request)
			if (err == nil) != tc.valid {
				t.Fatalf("request action validity = %v", err)
			}
			if tc.valid {
				got, readErr := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(&wire))
				if readErr != nil || got != request {
					t.Fatalf("subject changed: %v", readErr)
				}
			}
		})
	}
}

func TestOwnerReplyActionSubjectsAndFiniteCodes(t *testing.T) {
	other := infraorigin.Record{Root: "/target", RootID: strings.Repeat("b", 32)}
	owner := wirefixture.OwnerReplyFixture().OwnerRef
	for _, tc := range []struct {
		name    string
		action  ownerframe.OwnerAction
		target  infraorigin.Record
		startup infrastartup.StartupReference
		code    ownerframe.OwnerReplyCode
		valid   bool
	}{
		{name: "status", action: ownerframe.OwnerStatus, code: ownerframe.OwnerOK, valid: true},
		{name: "own accepted", action: ownerframe.OwnerEnsureOwn, target: infraorigin.Record{Root: "/owner", RootID: wirefixture.OwnerWireRoot}, startup: owner, code: ownerframe.OwnerOK, valid: true},
		{name: "own pending", action: ownerframe.OwnerEnsureOwn, target: infraorigin.Record{Root: "/owner", RootID: wirefixture.OwnerWireRoot}, startup: owner, code: ownerframe.OwnerPending, valid: true},
		{name: "own refused", action: ownerframe.OwnerEnsureOwn, code: ownerframe.OwnerRefused, valid: true},
		{name: "other accepted", action: ownerframe.OwnerEnsureOther, target: other, startup: owner, code: ownerframe.OwnerOK, valid: true},
		{name: "other pending", action: ownerframe.OwnerEnsureOther, target: other, startup: owner, code: ownerframe.OwnerPending, valid: true},
		{name: "other refused", action: ownerframe.OwnerEnsureOther, target: other, code: ownerframe.OwnerRefused, valid: true},
		{name: "status target", action: ownerframe.OwnerStatus, target: other, code: ownerframe.OwnerOK},
		{name: "status startup", action: ownerframe.OwnerStatus, startup: owner, code: ownerframe.OwnerOK},
		{name: "own missing startup", action: ownerframe.OwnerEnsureOwn, target: infraorigin.Record{Root: "/owner", RootID: wirefixture.OwnerWireRoot}, code: ownerframe.OwnerOK},
		{name: "own mismatched startup", action: ownerframe.OwnerEnsureOwn, target: infraorigin.Record{Root: "/owner", RootID: wirefixture.OwnerWireRoot}, startup: infrastartup.StartupReference{Sequence: 2, Epoch: owner.Epoch, IntentSHA256: owner.IntentSHA256}, code: ownerframe.OwnerOK},
		{name: "other missing startup", action: ownerframe.OwnerEnsureOther, target: other, code: ownerframe.OwnerPending},
		{name: "unknown code", action: ownerframe.OwnerStatus, code: "unbounded-diagnostic"},
		{name: "unknown action", action: "stop", code: ownerframe.OwnerOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := wirefixture.OwnerReplyFixture()
			reply.Action, reply.Target, reply.Startup, reply.Code = tc.action, tc.target, tc.startup, tc.code
			reply = ownerReplyWithRequiredObservation(reply)
			var wire bytes.Buffer
			err := ownerframe.WriteOwnerFrame(&wire, reply)
			if (err == nil) != tc.valid {
				t.Fatalf("reply action validity = %v", err)
			}
			if tc.valid {
				got, readErr := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(&wire))
				if readErr != nil || got != reply {
					t.Fatalf("subject changed: %v", readErr)
				}
			}
		})
	}
	for _, code := range []ownerframe.OwnerReplyCode{ownerframe.OwnerOK, ownerframe.OwnerPending, ownerframe.OwnerBusy, ownerframe.OwnerIncompatible, ownerframe.OwnerRefused, ownerframe.OwnerFault, ownerframe.OwnerTimeout} {
		reply := wirefixture.OwnerReplyFixture()
		reply.Code = code
		if err := ownerframe.WriteOwnerFrame(io.Discard, reply); err != nil {
			t.Fatalf("finite status code %q: %v", code, err)
		}
	}
}

func TestOwnerWriterRejectsOversizeBeforeIO(t *testing.T) {
	request := wirefixture.OwnerRequestFixture()
	request.Action = ownerframe.OwnerEnsureOther
	request.Target = infraorigin.Record{Root: "/" + strings.Repeat("x", controlrecord.MaxControlRecordSize), RootID: strings.Repeat("b", 32)}

	request.Context = infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}
	writer := &ownerTestWriter{}
	if err := ownerframe.WriteOwnerFrame(writer, request); !errors.Is(err, controlrecord.ErrControlRecordTooBig) || writer.calls != 0 {
		t.Fatalf("oversize reached writer: %v", err)
	}
}

func ownerReplyWithRequiredObservation(reply ownerframe.OwnerReply) ownerframe.OwnerReply {
	if reply.Action == ownerframe.OwnerEnsureOther {
		reply.Context = infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}
	}
	if reply.Code == ownerframe.OwnerOK && ownerframe.OwnPreparationAction(reply.Action) {
		reply.Disposition = infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}
	}
	return reply
}
