package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingreceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	submissiongate "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"

	probelog "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/commandlog"
	probeprogram "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/program"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingfixture"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	generationfixture "github.com/hishamkaram/delegation-layer/internal/app/migrationtarget/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestPrivateSubmissionGateRejectsCapturedGenerationAfterPublishedSuccessor(t *testing.T) {
	// These gate checks consume completed canonical record DATA. They do not
	// require a persistent daemon or a newly executed migration.
	store := inspectionfixture.NewInspectionStore(t)
	generationA := generationfixture.Binding(store.Root, "A", true)
	generationB := generationfixture.Binding(store.Root, "B", true)
	generationrecord.WritePrivate(t, store, generationB)
	generationrecord.WriteHistory(t, store, generationA, generationB)
	fixture := &historicalSupervisorFixture{root: store.Root, predecessor: generationA, successor: generationB}
	fixture.transition().RequireActive(t)
	fixture.transition().RequireComplete(t)

	if err := schedulingfixture.Write(fixture.root, generationB, pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true}); err != nil {
		t.Fatalf("publish generation B scheduling receipt: %v", err)
	}
	recorded, err := supervisorscheduling.OrdinarySchedulingRecorded(fixture.root, generationB)
	if err != nil || !recorded {
		t.Fatalf("generation B scheduling receipt was not durable: recorded=%t err=%v", recorded, err)
	}

	gate := submissiongate.SubmissionGate(fixture.root)
	if _, gateErr := gate(t.Context(), generationA); !errors.Is(gateErr, queueprotocol.ErrBinding) {
		t.Fatalf("captured generation A was admitted after generation B publication: %v", gateErr)
	}
	authorization, err := gate(t.Context(), generationB)
	if err != nil {
		t.Fatalf("published complete generation B was refused: %v", err)
	}
	if authorization.StagedLaunchCapability == nil || !authorization.StagedLaunchCapability.AddStashed || !authorization.StagedLaunchCapability.EnqueueByID {
		t.Fatalf("published generation B lost staged capability evidence: %+v", authorization)
	}
}

func TestPrivateSubmissionGateRejectsIncompleteStagedCapabilityEvidence(t *testing.T) {
	f := newPublicContinuationFixture(t)
	store, binding := f.store, f.client.Binding()
	if closeErr := f.client.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	path := schedulingreceipt.Path(store.Root)
	data := testfile.Read(t, path)
	var record map[string]json.RawMessage
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		t.Fatal(err)
	}
	capability, err := controlrecord.MarshalCanonical(pueue.StagedLaunchCapability{AddStashed: true})
	if err != nil {
		t.Fatal(err)
	}
	record["staged_launch"] = capability
	data, err = controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	authorization, gateErr := submissiongate.SubmissionGate(store.Root)(t.Context(), binding)
	if !errors.Is(gateErr, task.ErrEvidenceFault) || authorization.StagedLaunchCapability != nil {
		t.Fatalf("incomplete staged capability was admitted: authorization=%+v err=%v", authorization, gateErr)
	}
}

func TestPrivateAdmissionUsesPublishedGenerationWithStagedSuccessor(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	active := initial.Binding()
	activeReceipt := testfile.Read(t, schedulingreceipt.Path(store.Root))
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	candidate := installedGenerationCandidate(t, store, active)
	if candidate == active {
		t.Fatal("successor fixture did not change executable provenance")
	}
	deps.InitialSupervisorExecutable = candidate.ClientExecutable
	deps = withSupervisorProbeRouting(t, deps, owner)
	activeFiles := generationrecord.Snapshot(t, store.Root)
	probelog.ClearCommands(t, filepath.Dir(active.ConfigPath))

	for range 4 {
		admitted, admissionErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
		probefixture.SettleSupervisorProbeTestClient(t, admitted, admissionErr)
		if admissionErr != nil || admitted == nil {
			t.Fatalf("warm admission with staged successor failed: client=%v err=%v", admitted, admissionErr)
		}
		if got := admitted.Binding(); got != active {
			t.Fatalf("warm admission selected staged successor: got=%+v want active=%+v", got, active)
		}
		if closeErr := admitted.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}

	probelog.RequireNoCommands(t, filepath.Dir(active.ConfigPath))
	probelog.RequireStarts(t, filepath.Dir(active.ConfigPath), 1)
	generationrecord.RequireUnchanged(t, activeFiles)
	if got := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(got, activeReceipt) {
		t.Fatalf("warm admission changed R(A): got=%s want=%s", got, activeReceipt)
	}
}

func TestPrivateAdmissionRepairsStagedReceiptAgainstPublishedGeneration(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	active := initial.Binding()
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	activeReceipt := testfile.Read(t, schedulingreceipt.Path(store.Root))
	candidate := installedGenerationCandidate(t, store, active)
	schedulingreceipt.ReplaceBinding(t, store.Root, candidate)
	activeFiles := generationrecord.Snapshot(t, store.Root)
	probelog.ClearCommands(t, filepath.Dir(active.ConfigPath))

	admitted, admissionErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, admitted, admissionErr)
	if admissionErr != nil || admitted == nil {
		t.Fatalf("stale-receipt repair failed: client=%v err=%v", admitted, admissionErr)
	}
	if got := admitted.Binding(); got != active {
		t.Fatalf("repair changed the active generation: got=%+v want=%+v", got, active)
	}
	if got := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(got, activeReceipt) {
		t.Fatalf("repair did not publish R(A): got=%s want=%s", got, activeReceipt)
	}
	probelog.RequireSchedulingRepair(t, filepath.Dir(active.ConfigPath), 1)
	generationrecord.RequireUnchanged(t, activeFiles)
	if closeErr := admitted.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	probelog.ClearCommands(t, filepath.Dir(active.ConfigPath))
	warm, warmErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, warm, warmErr)
	if warmErr != nil || warm == nil || warm.Binding() != active {
		t.Fatalf("post-repair warm admission = client=%v binding=%+v err=%v", warm, bindingOfActiveGenerationClient(warm), warmErr)
	}
	probelog.RequireNoCommands(t, filepath.Dir(active.ConfigPath))
	if closeErr := warm.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

func TestPrivateAdmissionConcurrentStaleReceiptElectsOneRepairOwner(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	active := initial.Binding()
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	candidate := installedGenerationCandidate(t, store, active)
	activeReceipt := testfile.Read(t, schedulingreceipt.Path(store.Root))
	schedulingreceipt.ReplaceBinding(t, store.Root, candidate)
	activeFiles := generationrecord.Snapshot(t, store.Root)
	base := filepath.Dir(active.ConfigPath)
	probelog.ClearCommands(t, base)

	for _, admitted := range prepareSupervisorProbeAdmissions(t, store, deps, 16) {
		if got := admitted.Binding(); got != active {
			t.Fatalf("concurrent admission selected non-active generation: got=%+v want=%+v", got, active)
		}
		if closeErr := admitted.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	parallel := testfile.Read(t, filepath.Join(base, "parallel"))
	if count := bytes.Count(parallel, []byte("parallel\n")); count != 1 {
		t.Fatalf("stale receipt repair count=%d, want one owner; log=%q", count, parallel)
	}
	probelog.RequireNoStatus(t, base)
	probelog.RequireGroups(t, base, 3)
	probelog.RequireCapabilities(t, base, 1)
	probelog.RequireStarts(t, base, 1)
	generationrecord.RequireUnchanged(t, activeFiles)
	if got := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(got, activeReceipt) {
		t.Fatalf("concurrent repair did not leave R(A): got=%s", got)
	}
}

func TestPrivateAdmissionMalformedSchedulingReceiptIsNotOverwritten(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	active := initial.Binding()
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	malformed := []byte(`{"schema_version":`)
	if err = os.WriteFile(schedulingreceipt.Path(store.Root), malformed, 0o600); err != nil {
		t.Fatal(err)
	}
	activeFiles := generationrecord.Snapshot(t, store.Root)
	probelog.ClearCommands(t, filepath.Dir(active.ConfigPath))

	admitted, admissionErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, admitted, admissionErr)
	if admitted != nil {
		if closeErr := admitted.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if admissionErr == nil || !errors.Is(admissionErr, queueprotocol.ErrBinding) {
		t.Fatalf("malformed scheduling receipt error=%v, want binding error", admissionErr)
	}
	if got := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(got, malformed) {
		t.Fatalf("malformed receipt was overwritten: got=%s want=%s", got, malformed)
	}
	probelog.RequireNoCommands(t, filepath.Dir(active.ConfigPath))
	generationrecord.RequireUnchanged(t, activeFiles)
}

func TestPrivateAdmissionRepairsValidIncompleteSchedulingReceipt(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	active := initial.Binding()
	activeReceipt := testfile.Read(t, schedulingreceipt.Path(store.Root))
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	schedulingreceipt.WriteIncomplete(t, store.Root, active)
	activeFiles := generationrecord.Snapshot(t, store.Root)
	base := filepath.Dir(active.ConfigPath)
	probelog.ClearCommands(t, base)

	admitted, admissionErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, admitted, admissionErr)
	if admissionErr != nil || admitted == nil || admitted.Binding() != active {
		t.Fatalf("incomplete-receipt repair returned client=%v binding=%+v err=%v", admitted, bindingOfActiveGenerationClient(admitted), admissionErr)
	}
	if got := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(got, activeReceipt) {
		t.Fatalf("incomplete receipt was not upgraded to full R(A): got=%s want=%s", got, activeReceipt)
	}
	probelog.RequireSchedulingRepair(t, base, 1)
	generationrecord.RequireUnchanged(t, activeFiles)
	if closeErr := admitted.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

func TestPrivateAdmissionUpgradesCapabilitylessGenerationReceiptOnce(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	active := initial.Binding()
	activeReceipt := testfile.Read(t, schedulingreceipt.Path(store.Root))
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	schedulingreceipt.DropCapability(t, store.Root)
	base := filepath.Dir(active.ConfigPath)
	probelog.ClearCommands(t, base)

	admitted, admissionErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, admitted, admissionErr)
	if admissionErr != nil || admitted == nil || admitted.Binding() != active {
		t.Fatalf("capabilityless receipt upgrade returned client=%v binding=%+v err=%v", admitted, bindingOfActiveGenerationClient(admitted), admissionErr)
	}
	if got := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(got, activeReceipt) {
		t.Fatalf("capabilityless receipt was not upgraded to current evidence: got=%s want=%s", got, activeReceipt)
	}
	probelog.RequireSchedulingRepair(t, base, 1)
	if closeErr := admitted.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	probelog.ClearCommands(t, base)
	warm, warmErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, warm, warmErr)
	if warmErr != nil || warm == nil || warm.Binding() != active {
		t.Fatalf("warm admission after capability upgrade = client=%v binding=%+v err=%v", warm, bindingOfActiveGenerationClient(warm), warmErr)
	}
	probelog.RequireNoCommands(t, base)
	if closeErr := warm.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

func TestPrivateStatusRepairUpgradesCapabilitylessGenerationReceipt(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	supervisor, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, supervisor, err)
	if err != nil || supervisor == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", supervisor, err)
	}
	want := testfile.Read(t, schedulingreceipt.Path(store.Root))
	schedulingreceipt.DropCapability(t, store.Root)
	base := filepath.Dir(supervisor.Binding().ConfigPath)
	probelog.ClearCommands(t, base)

	controlContext, cancel := context.WithTimeout(t.Context(), pueue.PrivateStatusObservationTimeout)
	err = supervisorscheduling.EnsureAdmissionSchedulingContext(controlContext, store.Root, supervisor)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	if got := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(got, want) {
		t.Fatalf("status repair did not upgrade scheduling receipt: got=%s want=%s", got, want)
	}
	probelog.RequireNoStatus(t, base)
	probelog.RequireGroups(t, base, 2)
	probelog.RequireCapabilities(t, base, 1)
	probelog.RequireStarts(t, base, 1)
	parallel, readErr := os.ReadFile(filepath.Join(base, "parallel"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if count := bytes.Count(parallel, []byte("parallel\n")); count != 1 {
		t.Fatalf("status scheduling repair count=%d, want one; log=%q", count, parallel)
	}
	if closeErr := supervisor.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

func TestPrivateAdmissionRestartsExactStoppedPublishedGeneration(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	active := initial.Binding()
	activeReceipt := testfile.Read(t, schedulingreceipt.Path(store.Root))
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	activeFiles := generationrecord.Snapshot(t, store.Root)
	stopActiveGenerationEndpoint(t, active)

	admitted, admissionErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, admitted, admissionErr)
	if admissionErr != nil || admitted == nil || admitted.Binding() != active {
		t.Fatalf("stopped published generation restart returned client=%v binding=%+v err=%v", admitted, bindingOfActiveGenerationClient(admitted), admissionErr)
	}
	probelog.RequireStarts(t, filepath.Dir(active.ConfigPath), 2)
	generationrecord.RequireUnchanged(t, activeFiles)
	if got := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(got, activeReceipt) {
		t.Fatalf("exact-generation restart changed R(A): got=%s want=%s", got, activeReceipt)
	}
	if closeErr := admitted.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

func TestPrivateAdmissionRefusesUnavailablePublishedPair(t *testing.T) {
	for _, missingRole := range []string{"client", "daemon"} {
		t.Run(missingRole+" missing", func(t *testing.T) {
			testPrivateAdmissionUnavailablePublishedRole(t, missingRole)
		})
	}
}

func testPrivateAdmissionUnavailablePublishedRole(t *testing.T, missingRole string) {
	t.Helper()
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	active := initial.Binding()
	activeReceipt := testfile.Read(t, schedulingreceipt.Path(store.Root))
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	activeFiles := generationrecord.Snapshot(t, store.Root)
	stopOwnedActiveGenerationEndpoint(t, owner, active, deps.SupervisorOptions)
	missingPath := active.ClientExecutable
	if missingRole == "daemon" {
		missingPath = active.DaemonExecutable
	}
	if err = os.Remove(missingPath); err != nil {
		t.Fatal(err)
	}

	admitted, admissionErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, admitted, admissionErr)
	if admitted != nil {
		t.Fatalf("unavailable published pair returned a supervisor: %+v", admitted.Binding())
	}
	if !errors.Is(admissionErr, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("unavailable published pair error=%v, want migration required", admissionErr)
	}
	probelog.RequireStarts(t, filepath.Dir(active.ConfigPath), 1)
	generationrecord.RequireUnchanged(t, activeFiles)
	if got := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(got, activeReceipt) {
		t.Fatalf("refused recovery changed R(A): got=%s want=%s", got, activeReceipt)
	}
}

// The component daemon is finite. Join its actual Wait before closing its
// independently owned IPC listener and clearing stopped-fixture DATA markers.
// This models a stopped component; it is not a native Pueue shutdown proof.
func stopOwnedActiveGenerationEndpoint(t *testing.T, owner *componentfixture.Owner, binding supervisorref.SupervisorRef, options pueue.Options) {
	t.Helper()
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), options)
	defer cancel()
	waits := owner.DaemonWaits()
	if len(waits) != 1 {
		t.Fatalf("fixture daemon Wait count = %d, want one actual Start", len(waits))
	}
	if err := componentfixture.Await(ctx, waits); err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(binding.Endpoint, "unix:")
	owner.Retire(t, ctx, path)
	// Only readiness and PID DATA remain after retiring the owned socket.
	stopActiveGenerationEndpoint(t, binding)
}

func TestPrivateAdmissionWithoutPublishedGenerationBootstrapsStagedPair(t *testing.T) {
	store, deps, clientPath, daemonPath, owner := newFreshStagedGenerationFixture(t)
	base := filepath.Join(store.Root, ".supervisor")
	if _, err := os.Stat(filepath.Join(base, "supervisor.identity.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh fixture unexpectedly has a published generation: %v", err)
	}

	// Explicit canonical component setup, not public routing or native placement.
	before := len(owner.DaemonWaits())
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	admitted, err := supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(ctx, deps.supervisorLookup(), store, owner.SetupOptions(deps.SupervisorOptions))
	owner.OwnClient(admitted, err)
	owner.OwnDaemonClients(admitted, before)
	if err != nil || admitted == nil {
		t.Fatalf("fresh staged-pair admission failed: client=%v err=%v", admitted, err)
	}
	if admitted.Binding().ClientExecutable != clientPath || admitted.Binding().DaemonExecutable != daemonPath || admitted.Binding().ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || admitted.Binding().ClientSHA256 != "" || admitted.Binding().DaemonSHA256 != "" {
		t.Fatalf("fresh generation did not use selected installed roles: %+v", admitted.Binding())
	}
	complete, err := generationhistory.Complete(store.Root, admitted.Binding())
	if err != nil || !complete {
		t.Fatalf("fresh staged generation is incomplete: complete=%t err=%v", complete, err)
	}
	probelog.RequireStarts(t, base, 1)
	if closeErr := admitted.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

func installedGenerationCandidate(t *testing.T, store *taskdir.Store, active supervisorref.SupervisorRef) supervisorref.SupervisorRef {
	t.Helper()
	directory := supervisorfixturepaths.CanonicalTempDir(t)
	client, daemon := filepath.Join(directory, "pueue"), filepath.Join(directory, "pueued")
	probeprogram.Pair(t, store.RootID, client, daemon)
	candidate := active
	candidate.ClientExecutable, candidate.DaemonExecutable = client, daemon
	candidate.ClientSHA256, candidate.DaemonSHA256 = "", ""
	candidate.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	return candidate
}

func newFreshStagedGenerationFixture(t *testing.T) (*taskdir.Store, Dependencies, string, string, *componentfixture.Owner) {
	t.Helper()
	owner := componentfixture.New(t, componentfixture.Finite)
	store, err := taskdir.InitStore(owner.Root())
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(owner.Base(), "installed")
	client, daemon := filepath.Join(directory, "pueue"), filepath.Join(directory, "pueued")
	probeprogram.Pair(t, store.RootID, client, daemon)
	return store, Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: client}, client, daemon, owner
}

func stopActiveGenerationEndpoint(t *testing.T, binding supervisorref.SupervisorRef) {
	t.Helper()
	base := filepath.Dir(binding.ConfigPath)
	for _, path := range []string{
		filepath.Join(base, "ready"),
		filepath.Join(base, "run", "pueue.pid"),
		strings.TrimPrefix(binding.Endpoint, "unix:"),
	} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
}

func bindingOfActiveGenerationClient(client *pueue.Client) supervisorref.SupervisorRef {
	if client == nil {
		return supervisorref.SupervisorRef{}
	}
	return client.Binding()
}

func TestPrivateSubmissionGateAcceptsCompatibleTransportForPublishedGeneration(t *testing.T) {
	f := newPublicContinuationFixture(t)
	published := f.client.Binding()
	runtime := f.expectedRuntime(f.clientD, f.daemonD)
	before := generationrecord.Snapshot(t, f.owner.Root())
	if err := schedulingfixture.Write(f.owner.Root(), runtime, pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true}); err != nil {
		t.Fatal(err)
	}
	authorization, err := checkPrivateSubmissionGate(t, f.owner.Root(), runtime)
	if err != nil || authorization.StagedLaunchCapability == nil || !authorization.StagedLaunchCapability.AddStashed || !authorization.StagedLaunchCapability.EnqueueByID {
		t.Fatalf("compatible transport was treated as the published daemon generation: %+v %v", authorization, err)
	}
	generationrecord.RequireUnchanged(t, before)
	if got, found, readErr := bindingrecord.Read(f.owner.Root()); readErr != nil || !found || got != published {
		t.Fatalf("gate changed canonical generation: found=%t binding=%+v error=%v", found, got, readErr)
	}
}

func checkPrivateSubmissionGate(t *testing.T, root string, runtime supervisorref.SupervisorRef) (pueue.SubmissionAuthorization, error) {
	t.Helper()
	var authorization pueue.SubmissionAuthorization
	err := pueue.WithSupervisorLeaseContext(t.Context(), root, func(ctx context.Context) error {
		var gateErr error
		authorization, gateErr = submissiongate.SubmissionGate(root)(ctx, runtime)
		return gateErr
	})
	return authorization, err
}

func TestPrivateSubmissionGateCompatibleTransportPreservesIdentityGuards(t *testing.T) {
	for _, changed := range []string{"config", "resolved config", "endpoint", "canonical daemon", "mixed identity", "runtime receipt"} {
		t.Run(changed, func(t *testing.T) {
			f := newPublicContinuationFixture(t)
			runtime := f.expectedRuntime(f.clientD, f.daemonD)
			mutateCompatibleSubmissionEvidence(t, f, &runtime, changed)
			receipt := runtime
			if changed == "runtime receipt" {
				receipt = f.expectedRuntime(f.clientC, f.daemonC)
			}
			if err := schedulingfixture.Write(f.owner.Root(), receipt, pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true}); err != nil {
				t.Fatal(err)
			}
			before := generationrecord.Snapshot(t, f.owner.Root())
			authorization, err := checkPrivateSubmissionGate(t, f.owner.Root(), runtime)
			if !errors.Is(err, queueprotocol.ErrBinding) || authorization.StagedLaunchCapability != nil {
				t.Fatalf("compatible transport bypassed %s identity evidence: %+v %v", changed, authorization, err)
			}
			generationrecord.RequireUnchanged(t, before)
			f.assertNoContinuationWork(t, "")
		})
	}
}

func mutateCompatibleSubmissionEvidence(t *testing.T, f *publicContinuationFixture, runtime *supervisorref.SupervisorRef, changed string) {
	t.Helper()
	switch changed {
	case "config":
		runtime.ConfigDigest = taskdigest.ComputeSHA256([]byte("foreign config data"))
	case "resolved config":
		runtime.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("foreign resolved config data"))
	case "endpoint":
		runtime.Endpoint = "unix:" + filepath.Join(f.owner.Root(), ".supervisor", "foreign.socket")
	case "canonical daemon":
		writeConflictingLaunchWitness(t, f.owner.Root(), f.client.Binding())
	case "mixed identity":
		// Literal historical DATA combined with an installed-path marker is
		// invalid; it is never derived from installed executable contents.
		runtime.DaemonSHA256 = strings.Repeat("a", 64)
	case "runtime receipt":
		// The caller records C's capability while presenting runtime D.
	}
}
