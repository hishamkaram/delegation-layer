package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/acceptancereceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/wireenvelope"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	remoteupload "github.com/hishamkaram/delegation-layer/internal/remote/payload/upload"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
	filesource "github.com/hishamkaram/delegation-layer/internal/remotefiles/source"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	tasksubmitcommit "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitcommit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/app/remoteexit"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestRemoteActualStoreOpenRejectsReplacedRoot(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), fixture.store.Root, fixture.deps.storeDependencies().registry())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	pin, err := reader.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	root := fixture.store.Root
	moved := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-original")
	if err = os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if removeErr := os.RemoveAll(root); removeErr != nil {
			t.Error(removeErr)
		}
		if renameErr := os.Rename(moved, root); renameErr != nil {
			t.Error(renameErr)
		}
	}()
	replacement, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = replacement.Close(); err != nil {
		t.Fatal(err)
	}
	deps := fixture.deps
	deps.remoteRootPin = &pin
	store, openErr := openStoreContext(t.Context(), root, deps.storeDependencies(), true)
	if store != nil {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if openErr == nil {
		t.Fatal("replacement root granted mutation handle")
	}
	request := fixture.request(remoteprotocol.Reconcile)
	response := remoteFeature(deps).Execute(t.Context(), request)
	if response.Failure == nil {
		t.Fatal("replacement root granted remote recovery")
	}
}

func TestRemoteChangedPinRequiresMatchingImmutableIntent(t *testing.T) {
	fixture := newRemoteServerFixture(t, true)
	for _, digest := range []string{"", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		request := fixture.request(remoteprotocol.Status)
		changed := *request.Expected
		changed.RootInode++
		request.Expected = &changed
		request.IntentSHA256 = digest
		before := remoteStoreInventory(t, fixture.store.Root)
		response := remoteFeature(fixture.deps).Execute(t.Context(), request)
		if response.Failure == nil {
			t.Fatalf("mismatched intent exposed evidence: %+v", response)
		}
		if len(response.Envelope) != 0 {
			t.Fatal("mismatched intent retained evidence envelope")
		}
		if before != remoteStoreInventory(t, fixture.store.Root) {
			t.Fatal("passive mismatch wrote state")
		}
	}
}

func TestRemoteChangedPinRetainsInteractionEvents(t *testing.T) {
	fixture := remoteInteractiveBoundaryFixture(t)
	request := fixture.request(remoteprotocol.Events)
	expected := *request.Expected
	expected.RootInode++
	request.Expected = &expected
	before := remoteStoreInventory(t, fixture.store.Root)
	response := remoteFeature(fixture.deps).Execute(t.Context(), request)
	envelope := wireenvelope.Decode(t, response)
	if envelope.Interaction == nil || envelope.Interaction.TurnID != "turn-1" || len(envelope.Events) != 1 || envelope.Events[0].Kind != "ready" || envelope.Cursor == nil || *envelope.Cursor != 1 {
		t.Fatalf("passive interaction evidence lost: %+v", envelope)
	}
	if before != remoteStoreInventory(t, fixture.store.Root) {
		t.Fatal("passive interaction read wrote state")
	}
}

func remoteInteractiveBoundaryFixture(t *testing.T) *remoteServerFixture {
	t.Helper()
	return remoteInteractiveFixture(t, taskinteraction.CurrentVersion)
}

// remoteInteractiveFixture starts a task whose runner records this journal
// version; zero is the previous release.
func remoteInteractiveFixture(t *testing.T, version int) *remoteServerFixture {
	t.Helper()
	fixture := newRemoteServerFixture(t, false)
	request, meta, err := fixture.td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	fixture.intent.TaskID = "ffffffffffffffffffffffffffffffff"
	fixture.intent.Config.Interactive = true
	fixture.digest, err = intentrecord.Digest(fixture.intent)
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID = fixture.intent.TaskID
	request.RequestedConfig = fixture.intent.Config
	request.Remote.IntentSHA256 = fixture.digest
	meta.TaskID = request.TaskID
	meta.RequestedConfig = request.RequestedConfig
	meta.SpecSHA256 = ""
	td, err := fixture.store.CreateTask(request.TaskID, request, fixture.brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = td.BeginInteraction(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "ready", TurnID: "turn-1", Capabilities: &taskinteraction.InteractionCapabilities{Version: version, Clarification: true, Steering: true}}); err != nil {
		t.Fatal(err)
	}
	fixture.td, fixture.permit = td, permit
	return fixture
}

func TestRemoteContextCommandsHonorExpiredOperation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	root := filepath.Join(t.TempDir(), "uninitialized")
	arguments := Arguments{Values: commandinput.Values{Root: root, TaskID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}
	for _, command := range []string{"status", "collect", "cancel", "events"} {
		t.Run(command, func(t *testing.T) {
			arguments.Command = command
			result := runCommandContext(ctx, arguments, Dependencies{})
			if !errors.Is(result.err, context.Canceled) {
				t.Fatalf("command ignored operation cancellation: %v", result.err)
			}
			if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("canceled command initialized root: %v", err)
			}
		})
	}
}

func TestRemoteExistingOperationsRejectDifferentOriginIntent(t *testing.T) {
	fixture := newRemoteServerFixture(t, true)
	operations := []remoteprotocol.Operation{remoteprotocol.Status, remoteprotocol.Collect, remoteprotocol.Events, remoteprotocol.Cancel, remoteprotocol.Reply, remoteprotocol.Steer, remoteprotocol.Download}
	for _, operation := range operations {
		t.Run(string(operation), func(t *testing.T) {
			request := fixture.request(operation)
			request.IntentSHA256 = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
			request.Control = &remoteprotocol.Control{ID: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}
			request.Transfer = &remoteprotocol.TransferRequest{Selector: "payload"}
			before := remoteStoreInventory(t, fixture.store.Root)
			response := remoteFeature(fixture.deps).Execute(t.Context(), request)
			if response.Failure == nil || response.Failure.Code != "identity_mismatch" || len(response.Envelope) != 0 {
				t.Fatalf("wrong-origin operation accepted: %+v", response)
			}
			if before != remoteStoreInventory(t, fixture.store.Root) {
				t.Fatal("wrong-origin operation wrote state")
			}
		})
	}
}

func TestRemoteRecordedRootRejectsPathAlias(t *testing.T) {
	fixture := newRemoteServerFixture(t, true)
	request := fixture.request(remoteprotocol.Status)
	request.Root = fixture.store.Root + string(os.PathSeparator) + "."
	response := remoteFeature(fixture.deps).Execute(t.Context(), request)
	if response.Failure == nil || response.Failure.Code != "identity_mismatch" {
		t.Fatalf("root alias accepted: %+v", response)
	}
}

func TestRemoteEarlyAdmissionFailureProvesNoCreation(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	request := fixture.request(remoteprotocol.Admit)
	changed := *request.Expected
	changed.RootID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	request.Expected = &changed
	intent := *request.Intent
	intent.Destination = changed
	request.Intent = &intent
	before := remoteStoreInventory(t, fixture.store.Root)
	response := remoteFeature(fixture.deps).Execute(t.Context(), request)
	if response.TaskRecord != "not_created" || response.Failure == nil || response.Failure.Code != "identity_mismatch" || response.Existing {
		t.Fatalf("early admission error lost creation proof: %+v", response)
	}
	if before != remoteStoreInventory(t, fixture.store.Root) {
		t.Fatal("early rejected admission wrote state")
	}
	request.Operation = remoteprotocol.Reconcile
	response = remoteFeature(fixture.deps).Execute(t.Context(), request)
	if response.TaskRecord == "not_created" {
		t.Fatal("reconcile claimed no creation")
	}
}

func TestRemoteEarlyInvalidBriefIsNotCreated(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	request := fixture.request(remoteprotocol.Admit)
	request.Data = []byte("changed brief")
	before := remoteStoreInventory(t, fixture.store.Root)
	response := remoteFeature(fixture.deps).Execute(t.Context(), request)
	if response.TaskRecord != "not_created" || response.Failure == nil || response.Failure.Code != "brief_mismatch" {
		t.Fatalf("invalid brief creation state: %+v", response)
	}
	if before != remoteStoreInventory(t, fixture.store.Root) {
		t.Fatal("invalid brief mutated state")
	}
}

func TestRemoteFinalPinUncertaintyUsesPendingCLIExit(t *testing.T) {
	response := remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, TaskRecord: "unknown", Failure: remoteprotocol.FailureResponse("acceptance_unknown", remoteprotocol.ErrAcceptanceUnknown)}
	operationErr := &connretry.OperationError{Code: response.Failure.Code, Message: response.Failure.Message}
	err := fmt.Errorf("reconciling remote: %w", operationErr)
	if code := remoteexit.Code("dispatch", remotecommands.Report{Remote: &response}, err); code != 3 {
		t.Fatalf("uncertain admission exit%d, want pending3", code)
	}
	definite := &connretry.OperationError{Code: "request_conflict", Message: "different immutable request"}
	if code := remoteexit.Code("dispatch", remotecommands.Report{}, definite); code != 1 {
		t.Fatalf("definite conflict misclassified pending: %d", code)
	}
}

func (e *remoteServerExchange) exchange(ctx context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	var input bytes.Buffer
	framer := remotewire.Framer{Reader: &input, Writer: &input}
	if err := framer.WriteRequest(request); err != nil {
		return remoteprotocol.Response{}, err
	}
	received, err := framer.ReadRequest()
	if err != nil {
		return remoteprotocol.Response{}, err
	}
	response := remoteFeature(e.deps).Execute(ctx, received)
	e.calls++
	if !e.lost && request.Operation == e.loseOperation {
		e.lost = true
		return remoteprotocol.Response{}, io.ErrUnexpectedEOF
	}
	var output bytes.Buffer
	framer = remotewire.Framer{Reader: &output, Writer: &output}
	if err = framer.WriteResponse(response); err != nil {
		return remoteprotocol.Response{}, err
	}
	return framer.ReadResponse()
}

func TestRemoteWireLostReconcileAcknowledgmentPreservesAcceptedTask(t *testing.T) {
	fixture := newRemoteServerFixture(t, true)
	origin, originStore, err := openRemoteTestReference(t, fixture)
	if err != nil {
		t.Fatal(err)
	}
	before := remoteStoreInventory(t, fixture.store.Root)
	exchange := &remoteServerExchange{deps: fixture.deps, loseOperation: remoteprotocol.Reconcile}
	coordinator := remote.Coordinator{Exchange: exchange, Retry: connretry.RetryPolicy{Sleep: func(context.Context, time.Duration) error { return nil }}}
	response, err := coordinator.Reconcile(t.Context(), origin)
	if err != nil {
		t.Fatal(err)
	}
	envelope := wireenvelope.Decode(t, response)
	if exchange.calls != 2 || envelope.Publication != "committed" || !response.Existing {
		t.Fatalf("calls=%d response=%+v", exchange.calls, response)
	}
	if before != remoteStoreInventory(t, fixture.store.Root) {
		t.Fatal("terminal reconcile changed remote evidence")
	}
	if accepted, acceptedErr := acceptancereceipt.Read(t, originStore, fixture.intent.TaskID); acceptedErr != nil || accepted.TaskID != fixture.intent.TaskID {
		t.Fatalf("acceptance not retained: %+v %v", accepted, acceptedErr)
	}
}

func TestRemoteWireReconcileWaitsForCompleteRequest(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	request, meta, err := fixture.td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	// The original publisher stopped between linking task.json and meta.json.
	if err = os.Remove(filepath.Join(fixture.td.Dir, "meta.json")); err != nil {
		t.Fatal(err)
	}
	before := remoteStoreInventory(t, fixture.store.Root)
	fixture.deps.Environment = []string{}
	fixture.deps.PrepareProfile = func(taskspec.TaskRecord) (PreparedProfile, error) {
		t.Error("existing-only reconciliation attempted fresh preparation")
		return PreparedProfile{}, errors.New("unexpected preparation")
	}
	fixture.deps = fixture.deps.withCapturedEnvironmentContext(t.Context()).normalized()
	origin, store, err := openRemoteTestReference(t, fixture)
	if err != nil {
		t.Fatal(err)
	}
	coordinator := remote.Coordinator{Exchange: &remoteServerExchange{deps: fixture.deps}}
	response, err := coordinator.Reconcile(t.Context(), origin)
	requireUnknownRemoteAcceptance(t, response, err)
	if _, readErr := acceptancereceipt.Read(t, store, request.TaskID); !task.RecordAbsent(readErr) {
		t.Errorf("unexpected origin acceptance: %v", readErr)
	}
	if before != remoteStoreInventory(t, fixture.store.Root) {
		t.Fatal("reconciliation changed the incomplete destination")
	}
	// Only the original publication completes the prepared set. A retry can
	// now acknowledge the exact sealed task without another submission.
	completed, err := fixture.store.CreateTask(request.TaskID, request, fixture.brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = completed.Close(); err != nil {
		t.Fatal(err)
	}
	sealRemoteServerFixture(t, fixture.td)
	before = remoteStoreInventory(t, fixture.store.Root)
	response, err = coordinator.Reconcile(t.Context(), origin)
	accepted, readErr := acceptancereceipt.Read(t, store, request.TaskID)
	if err != nil || readErr != nil || !response.Existing || response.RequestSHA256 != fixture.digest ||
		accepted.IntentSHA256 != fixture.digest || wireenvelope.Decode(t, response).Publication != "committed" {
		t.Fatalf("retry: existing=%t receipt=%v err=%v", response.Existing, readErr, err)
	}
	if before != remoteStoreInventory(t, fixture.store.Root) {
		t.Fatal("retry changed the sealed destination")
	}
}

func requireUnknownRemoteAcceptance(t *testing.T, response remoteprotocol.Response, err error) {
	t.Helper()
	envelope := wireenvelope.Decode(t, response)
	exit := remoteexit.Code("remote", remotecommands.Report{Remote: &response}, err)
	if !errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) || exit != 3 || response.Existing || response.RequestSHA256 != "" ||
		response.TaskRecord != "unknown" || envelope.TaskRecord != "unknown" || envelope.Error == "" {
		t.Errorf("incomplete request: existing=%t record=%q exit=%d err=%v", response.Existing, response.TaskRecord, exit, err)
	}
}

func TestRemoteFirstAdmitRepairsPartialTaskOnce(t *testing.T) {
	supervisor := newOrdinarySubmissionReceiptFailureFixture(t)
	fixture := newPressureServer(t)
	fixture.deps = supervisor.partialDispatchDependencies(t).withCapturedEnvironmentContext(t.Context()).normalized()
	td, digest := fixture.destination.SeedPartial(t, supervisor.req, supervisor.meta)
	fixture.start(t)
	origin, store := fixture.origin(t)
	exchange := &resourceBoundaryExchange{server: remoteServerExchange{deps: fixture.deps}}
	coordinator := remote.Coordinator{Exchange: exchange}
	for i, operation := range []remoteprotocol.Operation{remoteprotocol.Admit, remoteprotocol.Reconcile} {
		response, err := coordinator.Dispatch(t.Context(), origin)
		if len(exchange.operations) != i+1 || exchange.operations[i] != operation {
			t.Fatalf("unexpected remote attempts: %v", exchange.operations)
		}
		envelope := wireenvelope.Decode(t, response)
		if err != nil || !response.Existing || response.RequestSHA256 != digest ||
			envelope.Error != "" || envelope.Admission != task.AdmissionAdmitted.String() {
			t.Fatalf("%s: existing=%t admission=%s failure=%+v err=%v", operation, response.Existing, envelope.Admission, envelope.Failure, err)
		}
		accepted, readErr := acceptancereceipt.Read(t, store, fixture.destination.Intent.TaskID)
		if readErr != nil || accepted.IntentSHA256 != digest {
			t.Fatalf("%s: missing matching origin receipt: %v", operation, readErr)
		}
		assertOrdinarySubmissionCommandCount(t, supervisor.commandLog, "add", 1)
		if operation == remoteprotocol.Admit {
			receipt, receiptErr := td.ReadSupervisorReceipt()
			if receiptErr != nil {
				t.Fatal(receiptErr)
			}
			runnerqueue.Running(t, supervisor.statusPath, fixture.destination.Store.RootID, fixture.destination.Intent.TaskID, receipt.NumericTaskID)
		}
	}
}

func TestRemoteConcurrentTerminalReconciliationPreservesOneStart(t *testing.T) {
	fixture := newRemoteServerFixture(t, true)
	before := remoteStoreInventory(t, fixture.store.Root)
	const readers = 6
	results := make(chan remoteprotocol.Response, readers)
	var group sync.WaitGroup
	for range readers {
		group.Add(1)
		go func() {
			defer group.Done()
			results <- remoteFeature(fixture.deps).Execute(t.Context(), fixture.request(remoteprotocol.Reconcile))
		}()
	}
	group.Wait()
	close(results)
	for response := range results {
		envelope := wireenvelope.Decode(t, response)
		if !response.Existing || envelope.Publication != "committed" {
			t.Fatalf("reconcile=%+v", response)
		}
	}
	if before != remoteStoreInventory(t, fixture.store.Root) {
		t.Fatal("concurrent reconciliation rewrote existing evidence")
	}
}

func TestRemoteWireSnapshotTransferResumesAfterLostChunkAcknowledgment(t *testing.T) {
	ctx := transferbudget.Context(t)
	fixture := newRemoteServerFixture(t, false)
	sourcePath := t.TempDir()
	content := bytes.Repeat([]byte("selected-dirty-input\n"), 6000)
	if err := os.WriteFile(filepath.Join(sourcePath, "input.txt"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := os.OpenRoot(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := source.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	manifest, err := (filesource.ManifestSource{Root: source}).BuildManifest(ctx, []string{"input.txt"})
	if err != nil {
		t.Fatal(err)
	}
	exchange := &remoteServerExchange{deps: fixture.deps, loseOperation: remoteprotocol.StageChunk}
	coordinator := remote.Coordinator{Exchange: exchange, Retry: connretry.RetryPolicy{Sleep: func(context.Context, time.Duration) error { return nil }}}
	cwd, err := remoteupload.UploadInputs(ctx, coordinator, fixture.intent, manifest, source)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(filepath.Join(cwd, "input.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !exchange.lost {
		t.Fatal("fault injection did not drop a chunk acknowledgment")
	}
	if !bytes.Equal(actual, content) {
		t.Fatal("staged bytes differ")
	}
	// Re-upload uses recorded complete bytes; it never changes the task identity.
	repeat, err := remoteupload.UploadInputs(ctx, coordinator, fixture.intent, manifest, source)
	if err != nil || repeat != cwd {
		t.Fatalf("repeat cwd=%q err=%v", repeat, err)
	}
}

func openRemoteTestReference(t *testing.T, fixture *remoteServerFixture) (*remote.Reference, *taskdir.Store, error) {
	t.Helper()
	store, err := openStore(filepath.Join(t.TempDir(), "origin"), fixture.deps.storeDependencies(), true)
	if err != nil {
		return nil, nil, err
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	reference, err := remote.OpenReference(t.Context(), store, fixture.intent.TaskID, true)
	if err != nil {
		return nil, nil, err
	}
	t.Cleanup(func() {
		if closeErr := reference.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = reference.SaveIntent(t.Context(), fixture.intent, fixture.brief); err != nil {
		return nil, nil, err
	}
	return reference, store, nil
}

// The real task store and canonical submission permit arbitrate this race. The
// supervisor fixture accepts commands but launches no native provider process.
func TestRemoteReconcileRacesOriginalSubmissionWithoutAnotherAdd(t *testing.T) {
	original := newOrdinarySubmissionReceiptFailureFixture(t)
	brief := []byte("ordinary submission receipt recovery")
	pin, err := original.store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request := *original.req
	request.TaskID = strings.Repeat("a", 32)
	identity := remoteprotocol.Identity{Host: "worker", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: original.store.Root, RootID: original.store.RootID, RootDevice: pin.Device(), RootInode: pin.Inode()}
	intent := remoteprotocol.Intent{Version: 1, OriginRootID: strings.Repeat("b", 32), TaskID: request.TaskID, Device: "worker", Executable: "delegate", Destination: identity, Provider: request.Provider, Config: request.RequestedConfig, RemoteCwd: request.CanonicalCwd, Brief: remoteprotocol.Descriptor{Name: "brief", Length: int64(len(brief)), SHA256: taskdigest.ComputeSHA256(brief)}}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	request.Remote = &taskremote.RemoteBinding{OriginRootID: intent.OriginRootID, IntentSHA256: digest}
	metadata := original.meta
	metadata.TaskID = request.TaskID
	metadata.SpecSHA256 = ""
	td, err := original.store.CreateTask(request.TaskID, &request, brief, &metadata)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	// The original operation holds its submission permit before its supervisor add.
	permit, err := td.ReserveSubmissionContext(t.Context(), original.supervisor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), SupervisorOptions: original.options, RunnerExecutable: original.runner, PrepareProfile: func(saved taskspec.TaskRecord) (PreparedProfile, error) {
		return fixtureturn.ExecutionProfile(&saved, "/usr/bin/true", nil), nil
	}}
	incoming := remoteprotocol.Request{Version: 1, Operation: remoteprotocol.Reconcile, Root: identity.Root, Expected: &identity, TaskID: intent.TaskID, Intent: &intent, Data: brief}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	result := remoteFeature(deps).Execute(ctx, incoming)
	envelope := wireenvelope.Decode(t, result)
	if !result.Existing || envelope.TaskRecord != "created" {
		t.Fatalf("matching in-flight request lost: %+v", result)
	}
	assertOrdinarySubmissionCommandCount(t, original.commandLog, "add", 0)
	// The same race after the marker is durable and before the add starts:
	// the hold runs reconcile inside the original's publication.
	hold := &submissionMarkerHold{marker: filepath.Join(td.Dir, "submit.json"), during: func() {
		requireRemoteReconcileAddsNothing(t, deps, incoming, original.commandLog)
	}}
	original.store.SetFaultInjector(hold)
	submitted := tasksubmitcommit.SubmitWithClient(td, &request, &metadata, original.supervisor, original.runner, permit)
	original.store.SetFaultInjector(nil)
	if submitted.Failure != nil {
		t.Fatalf("original submit failed: %v", submitted.Failure)
	}
	if !hold.held {
		t.Fatal("the original submission never published its marker")
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	runnerqueue.Stashed(t, original.statusPath, request.RootID, request.TaskID, 7)
	result = remoteFeature(deps).Execute(t.Context(), incoming)
	envelope = wireenvelope.Decode(t, result)
	if !result.Existing || envelope.Admission != "admitted" {
		t.Fatalf("reconcile lost accepted row: %+v", result)
	}
	assertOrdinarySubmissionCommandCount(t, original.commandLog, "add", 1)
}

// requireRemoteReconcileAddsNothing requires a matching reconcile to find the
// in-flight task and leave the supervisor without an add.
func requireRemoteReconcileAddsNothing(t *testing.T, deps Dependencies, incoming remoteprotocol.Request, commandLog string) {
	t.Helper()
	result := remoteFeature(deps).Execute(t.Context(), incoming)
	envelope := wireenvelope.Decode(t, result)
	if !result.Existing || envelope.TaskRecord != "created" {
		t.Errorf("matching request lost after the marker: %+v", result)
	}
	assertOrdinarySubmissionCommandCount(t, commandLog, "add", 0)
}

// submissionMarkerHold runs during once, after the submission marker's
// directory barrier and before the supervisor add can start.
type submissionMarkerHold struct {
	faultfixture.BaseFaultInjector
	marker string
	during func()
	held   bool
}

func (h *submissionMarkerHold) OnAfterLinkDirBarrier(destination string) error {
	if destination != h.marker || h.held {
		return nil
	}
	h.held = true
	h.during()
	return nil
}
