package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecli"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	remotedispatch "github.com/hishamkaram/delegation-layer/internal/app/remotecommands/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteexit"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressure"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/remoteintent"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/wireenvelope"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remoteretirement "github.com/hishamkaram/delegation-layer/internal/remote/payload/retirement"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

type remoteServerFixture struct {
	digest string
	store  *taskdir.Store
	td     *taskdir.TaskDir
	// permit is held by the runner of a fixture that is still running.
	permit *taskdir.StartPermit
	intent remoteprotocol.Intent
	brief  []byte
	deps   Dependencies
}

func newRemoteServerFixture(t *testing.T, sealed bool) *remoteServerFixture {
	t.Helper()
	store, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, metadata, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	identity := remoteprotocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: store.Root, RootID: store.RootID, RootDevice: pin.Device(), RootInode: pin.Inode()}
	brief := []byte("brief")
	intent := remoteprotocol.Intent{Version: 1, OriginRootID: strings.Repeat("b", 32), TaskID: strings.Repeat("a", 32), Device: "worker", Executable: "delegate", Destination: identity, Provider: original.Provider, Config: original.RequestedConfig, RemoteCwd: original.CanonicalCwd, Brief: remoteprotocol.Descriptor{Name: "brief", Length: 5, SHA256: taskdigest.ComputeSHA256(brief)}}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	request := *original
	request.TaskID = intent.TaskID
	request.Remote = &taskremote.RemoteBinding{OriginRootID: intent.OriginRootID, IntentSHA256: digest}
	meta := *metadata
	meta.TaskID = request.TaskID
	meta.SpecSHA256 = ""
	td, err := store.CreateTask(request.TaskID, &request, brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if sealed {
		sealRemoteServerFixture(t, td)
	}
	return &remoteServerFixture{digest: digest, store: store, td: td, intent: intent, brief: brief, deps: Dependencies{ResourceChecker: resourcecheck.Clear()}}
}

func sealRemoteServerFixture(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	sealRemoteServerFixtureEvidence(t, td)
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatal(errors.Join(cleanupErr, collectErr))
	}
}

func sealRemoteServerFixtureEvidence(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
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
	if err = td.WriteRawFiles("answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
}

func (f *remoteServerFixture) request(operation remoteprotocol.Operation) remoteprotocol.Request {
	return remoteintent.Request(operation, f.store.Root, &f.intent, f.digest, f.brief)
}

func TestRemoteHelloDoesNotInitializeMissingState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	response := remoteFeature(Dependencies{}).Execute(t.Context(), remoteprotocol.Request{Version: 1, Operation: remoteprotocol.Hello, Root: root})
	if response.Failure == nil || response.Failure.Code != "root_unavailable" {
		t.Fatalf("response=%+v", response)
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive hello initialized state: %v", err)
	}
}

func TestRemoteReconcileAbsentRequestCannotCreateWork(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	request := fixture.request(remoteprotocol.Reconcile)
	request.TaskID = strings.Repeat("d", 32)
	intent := fixture.intent
	intent.TaskID = request.TaskID
	request.Intent = &intent
	response := remoteFeature(fixture.deps).Execute(t.Context(), request)
	envelope := wireenvelope.Decode(t, response)
	if response.Existing || envelope.TaskRecord != "unknown" {
		t.Fatalf("absent request gained authority: %+v", response)
	}
	if _, err := os.Lstat(filepath.Join(fixture.store.Root, "tasks", request.TaskID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reconcile created absent task: %v", err)
	}
}

func TestRemoteReconcileRejectsConflictingImmutableIntent(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	request := fixture.request(remoteprotocol.Reconcile)
	intent := fixture.intent
	intent.Config.Model = "changed"
	request.Intent = &intent
	before, err := os.ReadFile(filepath.Join(fixture.td.Dir, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	response := remoteFeature(fixture.deps).Execute(t.Context(), request)
	if response.Failure == nil || response.Failure.Code != "request_conflict" {
		t.Fatalf("conflict not classified: %+v", response.Failure)
	}
	var envelope controlresponse.Envelope
	if decodeErr := json.Unmarshal(response.Envelope, &envelope); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if response.Existing || envelope.TaskRecord != "unknown" || envelope.Error == "" {
		t.Fatalf("conflicting request accepted: %+v", response)
	}
	after, err := os.ReadFile(filepath.Join(fixture.td.Dir, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("reconcile replaced immutable request")
	}
	if _, err = fixture.td.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("conflicting request submitted: %v", err)
	}
}

func TestRemoteRootPinChangePermitsPassiveReadAndRefusesCancellation(t *testing.T) {
	fixture := newRemoteServerFixture(t, true)
	request := fixture.request(remoteprotocol.Status)
	changed := *request.Expected
	changed.RootInode++
	request.Expected = &changed
	before := remoteStoreInventory(t, fixture.store.Root)
	response := remoteFeature(fixture.deps).Execute(t.Context(), request)
	envelope := wireenvelope.Decode(t, response)
	if !response.RootPinChanged || envelope.Publication != "committed" {
		t.Fatalf("passive read lost terminal outcome: %+v", response)
	}
	after := remoteStoreInventory(t, fixture.store.Root)
	if before != after {
		t.Fatal("root-pin passive observation wrote state")
	}
	request.Operation = remoteprotocol.Cancel
	request.Control = &remoteprotocol.Control{ID: strings.Repeat("e", 32)}
	response = remoteFeature(fixture.deps).Execute(t.Context(), request)
	if response.Failure == nil || response.Failure.Code != "root_pin_changed" {
		t.Fatalf("mutation allowed after pin change: %+v", response)
	}
	if before != remoteStoreInventory(t, fixture.store.Root) {
		t.Fatal("refused mutation wrote state")
	}
}

func remoteStoreInventory(t *testing.T, root string) string {
	t.Helper()
	var inventory strings.Builder
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		inventory.WriteString(path)
		inventory.WriteByte('\n')
		inventory.Write(data)
		inventory.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return inventory.String()
}

// A channel exchange serializes actual protocol frames, then calls the real
// server composition. It proves the wire/store boundary, not native SSH logout.
type remoteServerExchange struct {
	deps          Dependencies
	calls         int
	loseOperation remoteprotocol.Operation
	lost          bool
}

func (e *remoteServerExchange) Call(ctx context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	return e.exchange(ctx, request)
}

func TestRemoteReconcileDirectoryWithoutRequestRemainsUnknown(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	requestPath := filepath.Join(fixture.td.Dir, "task.json")
	if err := os.Remove(requestPath); err != nil {
		t.Fatal(err)
	}
	response := remoteFeature(fixture.deps).Execute(t.Context(), fixture.request(remoteprotocol.Reconcile))
	envelope := wireenvelope.Decode(t, response)
	if response.Existing || envelope.TaskRecord != "unknown" {
		t.Fatalf("directory became receipt: %+v", response)
	}
	if _, err := os.Lstat(requestPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing request was recreated: %v", err)
	}
	if _, err := fixture.td.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial directory submitted: %v", err)
	}
}

func TestRemotePinnedAdapterDoesNotInitializeMissingRoot(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	pin, err := fixture.store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "missing")
	store, openErr := (remoteLocalAdapter{deps: fixture.deps}).Open(t.Context(), root, true, &pin)
	if store != nil {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if openErr == nil {
		t.Fatal("pinned open initialized a different root")
	}
	if _, statErr := os.Stat(root); !os.IsNotExist(statErr) {
		t.Fatalf("pinned create changed missing root: %v", statErr)
	}
}

func TestRemoteLocalAdapterUsesExistingOnlyReconciliation(t *testing.T) {
	fixture := newPressureServer(t)
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.CPU}})
	fixture.deps.ResourceChecker = resources
	pin, err := fixture.destination.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	adapter := remoteLocalAdapter{deps: fixture.deps}
	request := fixture.destination.Request(remoteprotocol.Reconcile)
	binding := &taskremote.RemoteBinding{OriginRootID: fixture.destination.Intent.OriginRootID, IntentSHA256: request.IntentSHA256}
	response := wireenvelope.Decode(t, adapter.Admit(t.Context(), pin, request, binding, remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: fixture.destination.Intent.Destination, TaskRecord: "unknown"}))
	if response.TaskRecord != "unknown" {
		t.Fatalf("absent reconciliation changed creation state: %+v", response)
	}
	if checks, scopes := resources.Calls(); checks != 0 || scopes != 0 {
		t.Fatalf("reconcile ran admission checks=%d scopes=%d", checks, scopes)
	}
	request.Operation = remoteprotocol.Admit
	response = wireenvelope.Decode(t, adapter.Admit(t.Context(), pin, request, binding, remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: fixture.destination.Intent.Destination, TaskRecord: "not_created"}))
	if response.ResourceAdmission == nil || response.ResourceAdmission.Status != "pressure" {
		t.Fatalf("admission did not use the real destination gate: %+v", response)
	}
	if checks, scopes := resources.Calls(); checks != 1 || scopes != 0 {
		t.Fatalf("admit checks=%d scopes=%d", checks, scopes)
	}
}

func TestRemoteAdmitDoesNotAcknowledgeConflictingTask(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	pin, err := fixture.store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request := fixture.request(remoteprotocol.Admit)
	intent := fixture.intent
	intent.OriginRootID = strings.Repeat("e", 32)
	request.Intent = &intent
	request.IntentSHA256, err = intentrecord.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	binding := &taskremote.RemoteBinding{OriginRootID: intent.OriginRootID, IntentSHA256: request.IntentSHA256}
	adapter := remoteLocalAdapter{deps: fixture.deps}
	response := adapter.Admit(t.Context(), pin, request, binding, remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: intent.Destination})
	if response.Failure == nil || response.Failure.Code != "request_conflict" || response.Existing ||
		response.TaskRecord != "unknown" || response.RequestSHA256 != "" {
		t.Fatalf("conflicting admission: existing=%t record=%q failure=%+v", response.Existing, response.TaskRecord, response.Failure)
	}
}

func TestRemoteControlParsingDoesNotMaskReferenceFailure(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	id := strings.Repeat("a", 32)
	answers := filepath.Join(t.TempDir(), "missing-answers.json")
	report, err := remotecli.Origin(t.Context(), commandinput.Values{Command: "reply", Root: store.Root, TaskID: remoteprotocol.Handle(id), Answers: answers}, remoteFeature(Dependencies{ResourceChecker: resourcecheck.Clear()}))
	if !errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), answers) {
		t.Fatalf("local input failure masked the original reference failure: %v", err)
	}
	if report.TaskID != remoteprotocol.Handle(id) || report.Connectivity != "not_connected" {
		t.Fatalf("control parsing bypassed original report setup: %+v", report)
	}
}

func TestRemoteStorageAndLogArguments(t *testing.T) {
	handle := "remote:" + strings.Repeat("a", 32)
	for _, args := range [][]string{{"remote", "usage", handle, "--json"}, {"remote", "retire", handle, "--scope", "origin", "--dry-run", "--json"}, {"remote", "retire", handle, "--apply", "--json"}, {"logs", handle, "--stream", "stdout", "--limit", "65536", "--json"}, {"logs", handle, "--json"}} {
		if _, err := ParseArguments(args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for _, args := range [][]string{{"remote", "retire", handle, "--apply", "--dry-run"}, {"remote", "usage", handle, "--apply"}, {"remote", "retire", handle, "--scope", "all"}, {"logs", handle, "--limit", "1"}, {"logs", handle, "--stream", "other"}, {"logs", handle, "--stream", "stdout", "--limit", "65537"}, {"logs", strings.TrimPrefix(handle, "remote:"), "--stream", "stdout"}} {
		if _, err := ParseArguments(args); err == nil {
			t.Fatalf("invalid arguments accepted: %v", args)
		}
	}
}

func TestRemoteLogRangesTraverseWireWithoutCacheOrAbsolutePaths(t *testing.T) {
	fixture := newRemoteServerFixture(t, true)
	before := remoteStoreInventory(t, fixture.store.Root)
	request := fixture.request(remoteprotocol.Download)
	request.Intent, request.Data = nil, nil
	request.Transfer = &remoteprotocol.TransferRequest{Selector: "log:descriptors"}
	response, err := (&remoteServerExchange{deps: fixture.deps}).Call(t.Context(), request)
	if err != nil || response.Failure != nil {
		t.Fatalf("metadata: %v %+v", err, response.Failure)
	}
	if bytes.Contains(response.Envelope, []byte(fixture.store.Root)) || bytes.Contains(response.Envelope, []byte("answer")) {
		t.Fatal("metadata exposed path or raw output")
	}
	request.Transfer = &remoteprotocol.TransferRequest{Selector: "log:stdout", Length: 3}
	response, err = (&remoteServerExchange{deps: fixture.deps}).Call(t.Context(), request)
	if err != nil || response.Failure != nil || !bytes.Equal(response.Data, []byte("ans")) {
		t.Fatalf("range: %v %+v", err, response)
	}
	range1 := response.Transfer.Range
	if range1 == nil || !range1.Sealed || range1.RangeSHA256 != taskdigest.ComputeSHA256([]byte("ans")) {
		t.Fatalf("bad range metadata %+v", range1)
	}
	request.Transfer = &remoteprotocol.TransferRequest{Selector: "log:stdout", Offset: 3, Length: remoteprotocol.MaxDataBytes, Cursor: range1.Cursor}
	response, err = (&remoteServerExchange{deps: fixture.deps}).Call(t.Context(), request)
	if err != nil || response.Failure != nil || !bytes.Equal(response.Data, []byte("wer\n")) {
		t.Fatalf("next range: %v %+v", err, response)
	}
	if before != remoteStoreInventory(t, fixture.store.Root) {
		t.Fatal("log read mutated state")
	}
}

func TestRemoteStorageWholeErrorClassification(t *testing.T) {
	report := remotecommands.Report{Retirement: map[string]remoteretirement.RetirementReport{}}
	if got := remoteexit.Code("remote", report, io.EOF); got != 3 {
		t.Fatalf("transient exit %d", got)
	}
	if got := remoteexit.Code("remote", report, errors.Join(io.EOF, task.ErrEvidenceFault)); got != 1 {
		t.Fatalf("mixed fault hidden: %d", got)
	}
}

func TestRemoteAdmissionProjectsRetirementAfterWorkspaceValidationFailure(t *testing.T) {
	fixture := retiredRemoteServerFixture(t)
	var err error
	if err = os.RemoveAll(fixture.intent.RemoteCwd); err != nil {
		t.Fatal(err)
	}
	pin, err := fixture.store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request := fixture.request(remoteprotocol.Reconcile)
	response := remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: fixture.intent.Destination}
	adapter := remoteLocalAdapter{deps: fixture.deps}
	// Enter the local adapter directly to cover retirement becoming visible
	// after the server's earlier pre-admission check, on this first call.
	actual := adapter.Admit(t.Context(), pin, request, &taskremote.RemoteBinding{OriginRootID: fixture.intent.OriginRootID, IntentSHA256: fixture.digest}, response)
	envelope := wireenvelope.Decode(t, actual)
	if actual.TaskRecord != "created" || !actual.Existing || envelope.Error != "" || envelope.Publication != "committed" {
		t.Fatalf("known acceptance lost after retirement: %+v %+v", actual, envelope)
	}
	mixed := adapter.Retired(t.Context(), pin, request, actual, errors.Join(config.ErrInvalidCwd, os.ErrNotExist, task.ErrEvidenceFault))
	envelope = wireenvelope.Decode(t, mixed)
	if mixed.TaskRecord != "created" || envelope.Error == "" || envelope.Failure == nil || envelope.Failure.Code != "task_operation_failed" || remoteexit.Code("dispatch", remotecommands.Report{Remote: &mixed}, nil) != 1 {
		t.Fatalf("concrete joined fault hidden: %+v %+v", mixed, envelope)
	}
}

func retiredRemoteServerFixture(t *testing.T) *remoteServerFixture {
	t.Helper()
	fixture := newRemoteServerFixture(t, false)
	sealRemoteServerFixtureEvidence(t, fixture.td)
	owner, err := ownerlease.Acquire(t.Context(), t, fixture.td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	facts := lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "retirement-fixture", BootID: "fixture-boot", Deadline: time.Now().Add(time.Minute).UTC()}
	if _, err = fixture.td.RecordLifetimeIntentContext(t.Context(), facts); err != nil {
		t.Fatal(err)
	}
	if _, err = fixture.td.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID); err != nil {
		t.Fatal(err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	if _, cleanupErr, collectErr := fixture.td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatal(errors.Join(cleanupErr, collectErr))
	}
	if report, retireErr := remoteretirement.Retire(t.Context(), fixture.store, fixture.intent.TaskID, remotedata.Destination, true); retireErr != nil || !report.Applied {
		t.Fatalf("retirement: %+v %v", report, retireErr)
	}
	return fixture
}

func TestRetirementEvidenceFaultCannotDurablyRejectExistingTask(t *testing.T) {
	fixture := newRemoteServerFixture(t, false)
	journal, err := fixture.store.OpenRemoteInputJournalContext(t.Context(), fixture.intent.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = journal.Put("retirement.json", struct {
		Unexpected bool `json:"unexpected"`
	}{true})
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
	reference, err := remote.OpenReference(t.Context(), fixture.store, fixture.intent.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reference.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = reference.SaveIntent(t.Context(), fixture.intent, fixture.brief); err != nil {
		t.Fatal(err)
	}
	coordinator := remote.Coordinator{Exchange: &remoteServerExchange{deps: fixture.deps}}
	response, err := coordinator.Dispatch(t.Context(), reference)
	if !errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) || errors.Is(err, remote.ErrAdmissionRejected) || response.TaskRecord != "unknown" {
		t.Fatalf("retirement read fault became definite rejection: %+v %v", response, err)
	}
	response, err = coordinator.Reconcile(t.Context(), reference)
	if errors.Is(err, remote.ErrAdmissionRejected) || response.TaskRecord != "unknown" || response.Failure == nil || response.Failure.Code != "retirement_evidence_unavailable" {
		t.Fatalf("uncertain reference recorded a rejection: %+v %v", response, err)
	}
}

func TestRetiredReconciliationValidatesActualIntentBody(t *testing.T) {
	fixture := retiredRemoteServerFixture(t)
	request := fixture.request(remoteprotocol.Reconcile)
	changed := *request.Intent
	changed.RemoteCwd = t.TempDir()
	request.Intent = &changed
	response, err := (&remoteServerExchange{deps: fixture.deps}).Call(t.Context(), request)
	if err != nil || response.Existing || response.TaskRecord == "created" || response.Failure == nil {
		t.Fatalf("claimed digest authorized a different body: %+v %v", response, err)
	}
}

// laterJournalProofFault lets the first permitted barriers of one journal
// succeed and fails every later one.
type laterJournalProofFault struct {
	faultfixture.BaseFaultInjector

	journal  string
	permit   int
	barriers int
	refused  int
}

func (f *laterJournalProofFault) OnDirBarrier(path string) error {
	if path != f.journal {
		return nil
	}
	f.barriers++
	if f.barriers <= f.permit {
		return nil
	}
	f.refused++
	return errors.New("injected send marker proof failure")
}

// faultedRemoteStores opens the command's real stores with one fault
// injector, and leaves every other local operation to the command adapter.
type faultedRemoteStores struct {
	remoteLocalAdapter

	fault taskdir.FaultInjector
}

func (s faultedRemoteStores) Open(ctx context.Context, root string, create bool, pin *taskdir.RootPin) (*taskdir.Store, error) {
	store, err := s.remoteLocalAdapter.Open(ctx, root, create, pin)
	if err == nil {
		store.SetFaultInjector(s.fault)
	}
	return store, err
}

// A replayed dispatch whose recorded send marker cannot be proven may
// already have admitted the task, so the command reports a pending exit (3)
// with acceptance unknown and sends nothing: no connection reaches the
// destination and the reference is unchanged. This holds for a marker of
// this intent and for one of another intent, whose conflict is withheld
// until the marker is proven.
func TestRemoteDispatchOverAnUnprovenSendMarkerExitsPending(t *testing.T) {
	for _, marker := range []struct {
		name   string
		digest func(own string) string
	}{
		{"this intent", func(own string) string { return own }},
		{"another intent", func(string) string { return strings.Repeat("f", 64) }},
	} {
		t.Run(marker.name, func(t *testing.T) { assertUnprovenSendMarkerExitsPending(t, marker.digest) })
	}
}

func assertUnprovenSendMarkerExitsPending(t *testing.T, markerDigest func(own string) string) {
	t.Helper()
	f := newUnprovenDispatch(t, taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}, markerDigest)
	before := remoteJournalInventory(t, f.journal)
	report, err := remotecli.Origin(t.Context(), f.values, f.client)
	if err != nil {
		report.Error = err.Error()
	}
	code := remoteexit.Code("dispatch", report, err)
	if code != 3 || !errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, remoteprotocol.ErrConflict) || f.fault.refused == 0 {
		t.Fatalf("dispatch over an unproven send marker exited %d with %v after %d refused proofs; want pending exit 3 with acceptance unknown beside uncertainty and no conflict", code, err, f.fault.refused)
	}
	assertUnsentDispatchReport(t, report)
	if connections := f.destination.connections.Load(); connections != 0 {
		t.Fatalf("dispatch over an unproven send marker made %d destination connections; want none", connections)
	}
	if after := remoteJournalInventory(t, f.journal); after != before {
		t.Fatalf("dispatch over an unproven send marker changed the reference:\n%s\nwant\n%s", after, before)
	}
}

// The command says whether its caller named a mode. A repeat without one is
// the saved task's request and gets as far as its send marker; an explicit
// opposite mode is another request.
func TestRepeatedRemoteDispatchCommandKeepsAnOmittedMode(t *testing.T) {
	for _, omitted := range []bool{true, false} {
		t.Run(fmt.Sprintf("omitted=%t", omitted), func(t *testing.T) {
			f := newUnprovenDispatch(t, taskrequest.TaskConfig{Permission: "read-only", Budget: "1m", Interactive: true}, func(own string) string { return own })
			f.values.Config.Interactive, f.values.InteractionOmitted = false, omitted
			_, err := remotecli.Origin(t.Context(), f.values, f.client)
			if errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) != omitted || errors.Is(err, remoteprotocol.ErrConflict) == omitted {
				t.Fatalf("repeat of an interactive task = %v; want a conflict only for an explicit ordinary mode", err)
			}
		})
	}
}

// A reply to a saved remote task names the answers file that it cannot read.
func TestARemoteReplyNamesAnswersThatItCannotRead(t *testing.T) {
	f := newUnprovenDispatch(t, taskrequest.TaskConfig{Permission: "read-only", Budget: "1m", Interactive: true}, func(own string) string { return own })
	reply := commandinput.Values{Command: "reply", Root: f.values.Root, TaskID: remoteprotocol.Handle(f.values.TaskID), Answers: filepath.Join(t.TempDir(), "missing.json")}
	var output bytes.Buffer
	code := remotecli.Run(reply, f.client, nil, &output, io.Discard)
	if code == 0 || !strings.Contains(output.String(), `"reason_code":"input_file_not_found"`) || !strings.Contains(output.String(), `"next_action":"correct_request"`) {
		t.Fatalf("exit %d: %s", code, &output)
	}
}

// unprovenDispatch repeats a recorded dispatch whose send marker cannot be
// proven, so the command stops before it connects.
type unprovenDispatch struct {
	values      commandinput.Values
	client      remotecommands.Client
	destination *destinationListener
	journal     string
	fault       *laterJournalProofFault
}

func newUnprovenDispatch(t *testing.T, saved taskrequest.TaskConfig, markerDigest func(own string) string) unprovenDispatch {
	t.Helper()
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	origin := inspectionfixture.NewInspectionStore(t)
	destination := countingDestination(t)
	sshConfig := filepath.Join(t.TempDir(), "ssh_config")
	if err := os.WriteFile(sshConfig, []byte("Host worker\n  HostName 127.0.0.1\n  User runner\n  Port "+strconv.Itoa(destination.port)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	input := remotedispatch.Input{TaskID: strings.Repeat("d", 32), Device: "worker", SSHConfig: sshConfig, RemoteExecutable: "delegate", RemoteCwd: "/work", Provider: "claude:print", BriefBytes: []byte("brief"), Config: saved}
	recordedSendFixture(t, origin, input, destination.port, markerDigest)
	journal := filepath.Join(origin.Root, "remote-refs", input.TaskID)
	// The command's journal barriers are, in order: opening the reference,
	// proving the recorded intent, and proving the send marker its dispatch
	// preparation finds. Only the marker proof fails.
	fault := &laterJournalProofFault{journal: journal, permit: 2}
	adapter := remoteLocalAdapter{deps: Dependencies{ResourceChecker: resourcecheck.Clear()}}
	return unprovenDispatch{
		values:      commandinput.Values{Command: "dispatch", Root: origin.Root, TaskID: input.TaskID, Device: input.Device, SSHConfig: input.SSHConfig, RemoteExecutable: input.RemoteExecutable, RemoteCwd: input.RemoteCwd, Provider: input.Provider, BriefBytes: input.BriefBytes, Config: input.Config},
		client:      remotecommands.Client{Stores: faultedRemoteStores{remoteLocalAdapter: adapter, fault: fault}, Local: adapter, Envelopes: remoteview.Inspector{}},
		destination: destination, journal: journal, fault: fault,
	}
}

// assertUnsentDispatchReport checks the JSON report the command prints.
func assertUnsentDispatchReport(t *testing.T, report remotecommands.Report) {
	t.Helper()
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var decoded remotecommands.Report
	if err = json.Unmarshal(encoded, &decoded); err != nil || decoded.Error == "" || decoded.Remote != nil || decoded.Connectivity != "not_connected" {
		t.Fatalf("dispatch report = %s (%v); want an error, no remote response and no connection", encoded, err)
	}
}

// destinationListener is a local destination address that counts the
// connections it receives and serves none.
type destinationListener struct {
	port        int
	connections atomic.Int32
}

func countingDestination(t *testing.T) *destinationListener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address %v is not TCP", listener.Addr())
	}
	destination := &destinationListener{port: address.Port}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			destination.connections.Add(1)
			if closeErr := connection.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
	}()
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		<-done
	})
	return destination
}

// recordedSendFixture records the dispatch's intent at the origin and a send
// marker whose digest markerDigest derives from the intent's own.
func recordedSendFixture(t *testing.T, origin *taskdir.Store, input remotedispatch.Input, port int, markerDigest func(own string) string) {
	t.Helper()
	intent := remoteprotocol.Intent{Version: remoteprotocol.ProtocolVersion, OriginRootID: origin.RootID, TaskID: input.TaskID, Device: input.Device, SSHConfig: input.SSHConfig, Executable: input.RemoteExecutable, Destination: remoteprotocol.Identity{Host: "127.0.0.1", Port: port, User: "runner", HostKey: "SHA256:fixture", Root: "/var/state/delegate", RootID: strings.Repeat("e", 32)}, Provider: input.Provider, Config: input.Config, RemoteCwd: input.RemoteCwd, Brief: remoteprotocol.Descriptor{Name: "brief", Length: int64(len(input.BriefBytes)), SHA256: taskdigest.ComputeSHA256(input.BriefBytes)}}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	reference, err := remote.OpenReference(t.Context(), origin, input.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	err = reference.SaveIntent(t.Context(), intent, input.BriefBytes)
	if err = errors.Join(err, reference.Close()); err != nil {
		t.Fatal(err)
	}
	records, err := origin.OpenRemoteReferenceContext(t.Context(), input.TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = records.PutContext(t.Context(), "send-intent.json", remote.SendIntent{IntentSHA256: markerDigest(digest)})
	if err = errors.Join(err, records.Close()); err != nil {
		t.Fatal(err)
	}
}

// remoteJournalInventory lists a reference journal's record names and sizes.
func remoteJournalInventory(t *testing.T, journal string) string {
	t.Helper()
	entries, err := os.ReadDir(journal)
	if err != nil {
		t.Fatal(err)
	}
	var inventory strings.Builder
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			t.Fatal(infoErr)
		}
		inventory.WriteString(entry.Name())
		inventory.WriteString(" ")
		inventory.WriteString(info.ModTime().String())
		inventory.WriteString("\n")
	}
	return inventory.String()
}
