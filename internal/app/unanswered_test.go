package app

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func askRemote(t *testing.T, fixture *remoteServerFixture, id, text string) {
	t.Helper()
	request := taskinteraction.InteractionRequest{ID: id, TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: text, FreeText: true}}}
	if err := fixture.td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &request}); err != nil {
		t.Fatal(err)
	}
}

// observeRemote sends one request through the server and the wire. A moved pin
// is what an origin sees after the destination's root was replaced by a copy.
func observeRemote(t *testing.T, fixture *remoteServerFixture, operation remoteprotocol.Operation, movedPin bool) controlresponse.Envelope {
	t.Helper()
	request := fixture.request(operation)
	if movedPin {
		expected := *request.Expected
		expected.RootInode++
		request.Expected = &expected
	}
	response := remoteFeature(fixture.deps).Execute(t.Context(), request)
	if response.Failure != nil || response.RootPinChanged != movedPin {
		t.Fatalf("remote %s: %+v moved=%t", operation, response.Failure, response.RootPinChanged)
	}
	var wire bytes.Buffer
	framer := remotewire.Framer{Reader: &wire, Writer: &wire}
	if err := framer.WriteResponse(response); err != nil {
		t.Fatal(err)
	}
	received, err := framer.ReadResponse()
	if err != nil {
		t.Fatal(err)
	}
	var envelope controlresponse.Envelope
	if err = json.Unmarshal(received.Envelope, &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope
}

func endRemoteWithQuestionOpen(t *testing.T, version int) *remoteServerFixture {
	t.Helper()
	fixture := remoteInteractiveFixture(t, version)
	askRemote(t, fixture, "left-open", "Which?")
	if err := fixture.td.WriteRawFiles("answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if err := fixture.td.SealInteraction(); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err := fixture.permit.Release(); err != nil {
		t.Fatal(err)
	}
	if outcome, cleanup, err := fixture.td.Collect(predicateref.FixturePredicateRef()); outcome == nil || cleanup != nil || err != nil {
		t.Fatalf("publish: %v %v", cleanup, err)
	}
	return fixture
}

func TestRemoteReadsShowTheQuestionAnEndedTaskLeftOpen(t *testing.T) {
	fixture := endRemoteWithQuestionOpen(t, taskinteraction.CurrentVersion)
	for _, movedPin := range []bool{false, true} {
		for _, operation := range []remoteprotocol.Operation{remoteprotocol.Status, remoteprotocol.Collect, remoteprotocol.Events} {
			envelope := observeRemote(t, fixture, operation, movedPin)
			state := envelope.Interaction
			if envelope.Pending != nil || state == nil || !state.Closed || len(state.PendingRequests) != 0 || len(state.UnansweredRequests) != 1 || state.UnansweredRequests[0].ID != "left-open" {
				t.Errorf("%s after a moved pin %t: pending=%+v interaction=%+v", operation, movedPin, envelope.Pending, state)
			}
		}
	}
}

func TestCopiedRootReadsATaskOfThePreviousReleaseAsBefore(t *testing.T) {
	fixture := endRemoteWithQuestionOpen(t, 0)
	for _, operation := range []remoteprotocol.Operation{remoteprotocol.Status, remoteprotocol.Collect} {
		if envelope := observeRemote(t, fixture, operation, true); envelope.Outcome == nil || envelope.Interaction != nil {
			t.Errorf("%s: outcome=%+v interaction=%+v", operation, envelope.Outcome, envelope.Interaction)
		}
	}
}

func TestCopiedRootShowsAPreviousReleaseJournalAsItWasRecorded(t *testing.T) {
	fixture := remoteInteractiveFixture(t, 0)
	askRemote(t, fixture, "left-open", "Which?")
	stop, err := fixture.td.PrepareStop(strings.Repeat("e", 32), "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = stop.Release(); err != nil {
		t.Fatal(err)
	}
	state := observeRemote(t, fixture, remoteprotocol.Events, true).Interaction
	if state == nil || state.Closed || len(state.PendingRequests) != 1 {
		t.Fatalf("stopped task without a closed event: %+v", state)
	}
}

func TestCopiedRootDoesNotPresentAnOpenJournalAsALiveTask(t *testing.T) {
	fixture := remoteInteractiveBoundaryFixture(t)
	askRemote(t, fixture, "question", "Which?")
	if envelope := observeRemote(t, fixture, remoteprotocol.Status, true); envelope.Interaction != nil {
		t.Fatalf("copied root claimed a live interaction: %+v", envelope.Interaction)
	}
}

func TestDamagedJournalCannotHideAnOutcomeInACopiedRoot(t *testing.T) {
	fixture := endRemoteWithQuestionOpen(t, taskinteraction.CurrentVersion)
	testfile.Write(t, filepath.Join(fixture.td.Dir, "interaction", "00000000000000000001.json"), []byte("damaged"))
	envelope := observeRemote(t, fixture, remoteprotocol.Status, true)
	if envelope.Outcome == nil || envelope.Interaction != nil {
		t.Fatalf("outcome=%+v interaction=%+v", envelope.Outcome, envelope.Interaction)
	}
}

func TestLargestQuestionIsReadableOverTheWire(t *testing.T) {
	for name, text := range map[string]string{
		"plain":   strings.Repeat("x", 240*1024),
		"escaped": strings.Repeat("<", 40*1024),
	} {
		t.Run(name, func(t *testing.T) {
			fixture := remoteInteractiveBoundaryFixture(t)
			askRemote(t, fixture, "first", text)
			if err := fixture.td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "first"}); err != nil {
				t.Fatal(err)
			}
			askRemote(t, fixture, "second", text)
			envelope := observeRemote(t, fixture, remoteprotocol.Events, false)
			if envelope.Interaction == nil || len(envelope.Interaction.PendingRequests) != 1 || envelope.Interaction.PendingRequests[0].Questions[0].Text != text || len(envelope.Events) != 4 {
				t.Fatalf("largest question lost: %d events", len(envelope.Events))
			}
		})
	}
}
