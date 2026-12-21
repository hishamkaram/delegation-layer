package taskdir

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspection "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/cancelpoint"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"
)

func TestRootContextBindingRetainsOriginalToken(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	pin, err := store.PinRootContext(t.Context())
	testassert.Must(t, err)
	origin := taskrootbinding.RootContextCoordinates{Device: pin.Device() + 1, Inode: pin.Inode()}
	expected, err := taskrootbinding.ConnectorRootToken(store.RootID, origin)
	testassert.Must(t, err)
	record, err := readStoreRootRecord(t.Context(), store)
	testassert.Must(t, err)
	record.RequiredFeatures = append(record.RequiredFeatures, taskrootbinding.RootContextBindingFeature)
	record.ContextBinding = &taskrootbinding.RootContextBinding{Version: 1, Root: pin.Root(), Origin: origin, Accepted: taskrootbinding.RootContextCoordinates{Device: pin.Device(), Inode: pin.Inode()}, Challenge: strings.Repeat("a", 64), ConfirmedAt: "2026-11-20T00:00:00Z"}
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "root.json"), data, 0o600))
	actual, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	if actual != expected {
		t.Fatalf("root context binding did not retain original token: got %s, want %s", actual, expected)
	}
}

func TestRootContextMatchingLegacyDoesNotEnableFeature(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	pin, err := store.PinRootContext(t.Context())
	testassert.Must(t, err)
	token, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	before := testfiles.Snapshot(t, store.Root)
	reader := rootContextReader(t, store)
	_, err = reader.PrepareRootContextReconciliation(t.Context(), token, rootbinding.Coordinates(pin))
	if !errors.Is(err, ErrRootContextNotRequired) {
		t.Fatalf("matching legacy root proposed cutover: %v", err)
	}
	if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
		t.Fatal("unnecessary prepare changed root")
	}
}

type rootContextTestGate func(context.Context, RootPin, func(context.Context) error) error

func (gate rootContextTestGate) WithQuiescentRoot(ctx context.Context, pin RootPin, operation func(context.Context) error) error {
	return gate(ctx, pin, operation)
}

func rootContextGate(t *testing.T, store *Store) RootContextReconciliationGate {
	t.Helper()
	return rootContextTestGate(func(ctx context.Context, pin RootPin, operation func(context.Context) error) error {
		actual, err := store.PinRootContext(ctx)
		if err != nil || !actual.Equal(pin) {
			return errors.Join(err, taskfault.ErrIdentityMismatch)
		}
		// Successful SH acquisition proves the application gate is entered
		// before storage's EX acquisition, rather than after it.
		if err = store.maintLock.LockSHNonblockingContext(ctx); err != nil {
			t.Errorf("gate entered after maintenance EX: %v", err)
			return err
		}
		if err = store.maintLock.Unlock(); err != nil {
			return err
		}
		return operation(ctx)
	})
}

func rootContextOrigin(t *testing.T, store *Store) (taskrootbinding.RootContextCoordinates, string) {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	testassert.Must(t, err)
	origin := taskrootbinding.RootContextCoordinates{Device: pin.Device() + 13, Inode: pin.Inode()}
	token, err := taskrootbinding.ConnectorRootToken(store.RootID, origin)
	testassert.Must(t, err)
	return origin, token
}

func rootContextReader(t *testing.T, store *Store) *ReadOnlyStore {
	t.Helper()
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	return reader
}

func TestRootContextPrepareIsPassiveWithoutMaintenanceLock(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	testassert.Must(t, os.Remove(filepath.Join(store.Root, ".maintenance.lock")))
	reader := rootContextReader(t, store)
	before := testfiles.Snapshot(t, store.Root)
	prepared, err := reader.PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	if prepared.RootID != store.RootID || prepared.TokenSHA256 != taskdigest.ComputeSHA256([]byte(token)) || prepared.Challenge == "" || prepared.AlreadyReconciled {
		t.Fatalf("invalid preparation: %+v", prepared)
	}
	if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
		t.Fatal("passive preparation changed state")
	}
}

func rootContextWriteTask(t *testing.T, store *Store, token string) *taskspec.TaskRecord {
	t.Helper()
	request, _, _ := taskfixture.Input(t, store.RootID)
	request.ConnectorContext = &taskconnector.ConnectorContext{RootToken: token, Project: taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: request.CanonicalCwd}}
	testassert.Must(t, taskspec.ValidateTaskRecord(request))
	directory := filepath.Join(store.Root, "tasks", request.TaskID)
	testassert.Must(t, os.MkdirAll(directory, 0o700))
	data, err := controlrecord.MarshalCanonical(request)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(directory, "task.json"), data, 0o600))
	return request
}

func rootContextWriteInspection(t *testing.T, store *Store, token string) string {
	t.Helper()
	request, _, _ := taskfixture.Input(t, store.RootID)
	request.ConnectorContext = &taskconnector.ConnectorContext{RootToken: token, Project: taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: request.CanonicalCwd}}
	data, err := controlrecord.MarshalCanonical(request)
	testassert.Must(t, err)
	identity := taskfixture.ID(t)
	base := t.TempDir()
	record := inspection.RequestRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: request.TaskID,
		OperationID: identity, Task: *request, TaskSHA256: taskdigest.ComputeSHA256(data),
		Group: inspection.GroupForRoot(store.RootID), Label: inspection.LabelForIdentity(store.RootID, identity),
		CreatedAt: "2026-11-20T00:00:00Z", Deadline: time.Date(2026, 11, 20, 0, 1, 0, 0, time.UTC).Format(time.RFC3339Nano),
		Binding: inspection.Binding{
			DefinitionRevision: "inspection-v1", DefinitionSHA256: strings.Repeat("a", 64),
			HelperExecutable: filepath.Join(base, "helper"), WorkerExecutable: filepath.Join(base, "worker"),
			ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
			Supervisor: supervisorref.SupervisorRef{
				ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, ClientExecutable: filepath.Join(base, "pueue"),
				ResolvedConfigSHA256: strings.Repeat("c", 64), ConfigPath: filepath.Join(base, "pueue.yml"),
				ConfigDigest: strings.Repeat("b", 64), Endpoint: filepath.Join(base, "pueue.sock"), ObservedVersion: "fixture-v1",
			},
		},
	}
	testassert.Must(t, inspection.ValidateRequestRecord(record, store.RootID))
	data, err = controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	directory := filepath.Join(store.Root, "inspections", identity)
	testassert.Must(t, os.MkdirAll(directory, 0o700))
	path := filepath.Join(directory, "request.json")
	testassert.Must(t, os.WriteFile(path, data, 0o600))
	return path
}

func TestRootContextReconciliationPreservesHistoryAndReopens(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	currentToken := connectorfixture.Enable(t, store)
	_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", currentToken)
	testassert.Must(t, err)
	closed := executionfixture.WithAnswer(t, store.RootID, store.CreateTask, "saved answer")
	executionfixture.Collect(t, closed.Collect)
	origin, token := rootContextOrigin(t, store)
	request := rootContextWriteTask(t, store, token)
	request.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "operation", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
	requestBytes, err := controlrecord.MarshalCanonical(request)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "tasks", request.TaskID, "task.json"), requestBytes, 0o600))
	inspectionPath := rootContextWriteInspection(t, store, token)
	identity, err := store.RecordedTaskIdentityContext(t.Context(), request.TaskID)
	testassert.Must(t, err)
	receipt, err := identity.ConnectorReceipt()
	testassert.Must(t, err)
	before := rootContextEvidenceBytes(t, store.Root)
	reader := rootContextReader(t, store)
	prepared, err := reader.PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	if prepared.TaskRequests != 2 || prepared.InspectionRequests != 1 {
		t.Fatalf("incomplete request inventory: %+v", prepared)
	}
	_, err = store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, store))
	testassert.Must(t, err)
	after := rootContextEvidenceBytes(t, store.Root)
	delete(before, "root.json")
	delete(after, "root.json")
	if !reflect.DeepEqual(before, after) {
		t.Fatal("reconciliation changed historical evidence")
	}
	if after[filepath.ToSlash(strings.TrimPrefix(inspectionPath, store.Root+string(filepath.Separator)))] == nil {
		t.Fatal("inspection evidence disappeared")
	}
	afterIdentity, err := store.RecordedTaskIdentityContext(t.Context(), request.TaskID)
	testassert.Must(t, err)
	if !bytes.Equal(identity.data, afterIdentity.data) {
		t.Fatal("historical immutable request changed")
	}
	afterReceipt, err := reader.ReadConnectorReceiptContext(t.Context(), request.TaskID)
	testassert.Must(t, err)
	if !reflect.DeepEqual(receipt, afterReceipt) {
		t.Fatal("historical connector receipt changed")
	}
	reopened, err := OpenStore(store.Root)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, reopened.Close()) }()
	actual, err := reopened.RootTokenContext(t.Context())
	testassert.Must(t, err)
	if actual != token {
		t.Fatal("reopen lost the retained token")
	}
	committed, err := reopened.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, reopened))
	testassert.Must(t, err)
	if !committed.AlreadyReconciled {
		t.Fatal("matching committed challenge was not idempotent")
	}
	testassert.Must(t, reopened.EnableWorkspaceConnectorContext(t.Context(), true, true))
	actual, err = reopened.RootTokenContext(t.Context())
	testassert.Must(t, err)
	if actual != token {
		t.Fatal("later root feature upgrade lost the binding")
	}
}

func rootContextEvidenceBytes(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	testassert.Must(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(relative)] = data
		return nil
	}))
	return files
}

func TestRootContextInventoryRejectsMixedAndPartialHistory(t *testing.T) {
	for _, family := range []string{"tasks", "inspections"} {
		t.Run(family, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			origin, token := rootContextOrigin(t, store)
			path := ""
			if family == "tasks" {
				request := rootContextWriteTask(t, store, token)
				path = filepath.Join(store.Root, "tasks", request.TaskID, "task.json")
			} else {
				path = rootContextWriteInspection(t, store, token)
			}
			reader := rootContextReader(t, store)
			_, err := reader.PrepareRootContextReconciliation(t.Context(), token, origin)
			testassert.Must(t, err)
			original, err := os.ReadFile(path)
			testassert.Must(t, err)
			mixed := rootContextMixedRequest(t, family, original, token)
			testassert.Must(t, os.WriteFile(path, mixed, 0o600))
			if _, err = reader.PrepareRootContextReconciliation(t.Context(), token, origin); err == nil {
				t.Fatal("mixed token history was accepted")
			}
			testassert.Must(t, os.WriteFile(path, original, 0o600))
			testassert.Must(t, os.WriteFile(filepath.Join(filepath.Dir(path), "stage.unresolved.tmp"), []byte("partial"), 0o600))
			if _, err = reader.PrepareRootContextReconciliation(t.Context(), token, origin); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("unresolved stage was accepted: %v", err)
			}
			testassert.Must(t, os.Remove(filepath.Join(filepath.Dir(path), "stage.unresolved.tmp")))
			testassert.Must(t, os.Remove(path))
			if _, err = reader.PrepareRootContextReconciliation(t.Context(), token, origin); err == nil {
				t.Fatal("missing canonical request was accepted")
			}
		})
	}
}

func rootContextMixedRequest(t *testing.T, family string, original []byte, token string) []byte {
	t.Helper()
	mixed := bytes.ReplaceAll(original, []byte(token), []byte(strings.Repeat("f", 64)))
	if family == "inspections" {
		// Keep the request valid so this case reaches the token comparison,
		// rather than merely failing the inspection's embedded-task checksum.
		var request inspection.RequestRecord
		testassert.Must(t, controlrecord.DecodeStrict(mixed, &request))
		data, err := controlrecord.MarshalCanonical(request.Task)
		testassert.Must(t, err)
		request.TaskSHA256 = taskdigest.ComputeSHA256(data)
		testassert.Must(t, inspection.ValidateRequestRecord(request, request.RootID))
		mixed, err = controlrecord.MarshalCanonical(request)
		testassert.Must(t, err)
	}
	return mixed
}

func TestRootContextConfirmationRefusesStaleChallengeAndRequiresGate(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	reader := rootContextReader(t, store)
	prepared, err := reader.PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	gate := rootContextGate(t, store)
	before := testfiles.Snapshot(t, store.Root)
	if _, err = store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, false, gate); err == nil {
		t.Fatal("confirmation accepted missing offline attestation")
	}
	if _, err = store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, nil); err == nil {
		t.Fatal("confirmation accepted missing runtime gate")
	}
	if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
		t.Fatal("refused confirmation changed state")
	}
	rootContextWriteTask(t, store, token)
	if _, err = store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, gate); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("stale history challenge was accepted: %v", err)
	}
	prepared, err = reader.PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	other, err := OpenStore(store.Root)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, other.Close()) }()
	testassert.Must(t, other.maintLock.LockSHNonblocking())
	_, err = store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, gate)
	testassert.Must(t, other.maintLock.Unlock())
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("confirmation bypassed real maintenance SH: %v", err)
	}
}

// Regression (#212): an observation that ended while reading a canonical task
// request was wrapped as an evidence fault and blamed on that task.
func TestRootContextPrepareTaskRequestReadKeepsInterruption(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	rootContextWriteTask(t, store, token)
	ctx := cancelpoint.At(t.Context(), cancelpoint.Site{Caller: ".(*TaskDir).recordedTaskIdentityContext", Callee: ".(*Store).readBytesContext"})
	_, err := rootContextReader(t, store).PrepareRootContextReconciliation(ctx, token, origin)
	if !ctx.Fired() {
		t.Fatal("observation never reached the canonical task request read")
	}
	if !prooferr.ContextInterruptionOnly(err) {
		t.Fatalf("ended task request read = %v, want pure interruption", err)
	}
}

// Regression (#212): an observation that ended at the closing root pin was
// joined with an identity mismatch although no identity change was observed.
func TestRootContextOriginClosingPinKeepsInterruption(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	token, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	ctx := cancelpoint.At(t.Context(), cancelpoint.Site{After: ".(*Store).readRootContextRecord", Caller: ".(*ReadOnlyStore).RootContextOrigin", Callee: ".(*Store).PinRootContext"})
	_, found, err := rootContextReader(t, store).RootContextOrigin(ctx, token)
	if !ctx.Fired() {
		t.Fatal("observation never reached the closing root pin")
	}
	if found || !prooferr.ContextInterruptionOnly(err) {
		t.Fatalf("ended closing pin: found=%v err=%v, want pure interruption", found, err)
	}
}

func TestRootContextOriginClosingPinKeepsNativeFailure(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	token, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	reader := rootContextReader(t, store)
	ctx := &lookupFaultContext{
		Context:    t.Context(),
		checkpoint: cancelpoint.At(t.Context(), cancelpoint.Site{After: ".(*Store).readRootContextRecord", Caller: ".(*ReadOnlyStore).RootContextOrigin", Callee: ".(*Store).PinRootContext"}),
		inject:     func() { denyRootLookup(t, store) },
	}
	_, found, err := reader.RootContextOrigin(ctx, token)
	if !ctx.checkpoint.Fired() || found || !errors.Is(err, os.ErrPermission) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("closing pin found=%v, err=%v, want permission failure without an identity verdict", found, err)
	}
}

func TestRootContextPrepareKeepsRetirementReadFault(t *testing.T) {
	store := retentionStore(t)
	origin, token := rootContextOrigin(t, store)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	publishedRetirementTask(t, td)
	reader := rootContextReader(t, store)
	ctx := unreadableRetirementAt(t, store, td, cancelpoint.At(t.Context(), cancelpoint.Site{Caller: ".(*TaskDir).recordedTaskIdentityContext", Callee: ".(*Store).readBytesContext"}))
	_, err := reader.PrepareRootContextReconciliation(ctx, token, origin)
	if !ctx.checkpoint.Fired() || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, controlrecord.ErrDuplicateKey) || errors.Is(err, taskretirement.ErrTaskPruned) {
		t.Fatalf("prepare after retirement = %v, want both the missing task and the unreadable retirement record", err)
	}
}
