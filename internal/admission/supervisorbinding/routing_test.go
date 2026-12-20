package supervisorbinding

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/scopefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorlaunchscope "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type admissionRoutingFunc func(context.Context, *taskdir.Store, infralaunch.LaunchContext) (infradisposition.Disposition, error)

func (f admissionRoutingFunc) EnsurePrivate(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, error) {
	return f(ctx, store, selected)
}

type admissionContinuationRouting struct {
	admissionRoutingFunc
	prepare func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error)
}

func (r admissionContinuationRouting) PrepareContinuation(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	return r.prepare(ctx, store, selected, source)
}

func TestContinuationAdmissionKeepsOriginalSourceAfterCandidateMerge(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	clientPath := writeAdmissionRoutingClient(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	digest := taskdigest.ComputeSHA256([]byte("original metadata fixture"))
	original := supervisorfixturegeneration.ContinuationSupervisorRef(store.Root, digest, "unix:"+filepath.Join(store.Root, "original.sock"))
	meta := taskmeta.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: request.RootID, TaskID: request.TaskID,
		RequestedConfig: request.RequestedConfig, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest},
		Containment: "fixture-only", Approval: "never", ProviderExecutable: original.ClientExecutable, ProviderVersion: "fixture-v2",
		PublisherBuild: "routing-fixture", PublisherVersion: "routing-fixture", Predicate: predicateref.FixturePredicateRef(),
		SupervisorConfig: original, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	td, err := store.CreateTask(request.TaskID, &request, []byte("inspection brief"), &meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = td.Close(); err != nil {
		t.Fatal(err)
	}
	source, err := supervisorbinding.NewSavedBindingSource(store.RootID, infrabinding.SavedBindingTaskMetadata, request.TaskID, "", original)
	if err != nil {
		t.Fatal(err)
	}
	derived := original
	derived.ConfigDigest = taskdigest.ComputeSHA256([]byte("previously selected generation"))
	selection := supervisorconfiguration.AdmissionSelection{SavedSupervisor: &derived, ContinuationSource: source}
	// The new task does not exist. Original metadata, not this task ID or the
	// derived binding, must own continuation recovery throughout admission.
	resolved, err := Resolve(t.Context(), selection, store, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	if err != nil || resolved.ContinuationSource != source {
		t.Fatalf("continuation tried to read successor metadata: %v", err)
	}
	candidate := scopefixture.Candidate(request)
	candidate.Inspection.Environment = []string{"TMPDIR=/selected-provider"}
	candidate.Inspection.Runtime.Environment = slices.Clone(candidate.Inspection.Environment)
	refused := errors.New("fixture stops at continuation owner")
	calls := 0
	routing := admissionContinuationRouting{prepare: func(_ context.Context, actual *taskdir.Store, selected infralaunch.LaunchContext, observed infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		assertAdmissionRoutingScope(t, selected, clientPath)
		if actual != store || observed != source {
			t.Fatal("continuation lost original metadata")
		}
		return infradisposition.Disposition{}, refused
	}}
	options := supervisorconfiguration.AdmissionOptions{Routing: routing, InitialExecutable: clientPath, Control: supervisorlaunchscope.OptionsForEnvironment(pueue.Options{}, []string{"TMPDIR=/captured-caller"})}
	client, err := PrepareContext(t.Context(), resolved, options, store, candidate, "")
	if client != nil || !errors.Is(err, refused) || calls != 1 {
		t.Fatalf("derived candidate used strict Saved recovery or early scope: calls=%d err=%v", calls, err)
	}
	var staged *admissionfailure.StageError
	if !errors.As(err, &staged) || staged.Stage() != "start-supervisor" {
		t.Fatal("continuation changed its public failure stage")
	}
}

func (admissionRoutingFunc) RecoverSaved(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{}, errors.New("unexpected saved route")
}

func (admissionRoutingFunc) PrepareContinuation(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{}, errors.New("unexpected continuation routing")
}

func (admissionRoutingFunc) MigrateOwn(context.Context, *taskdir.Store, infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, errors.New("unexpected manual route")
}

func TestAdmissionRoutingCapturesFinalCandidateControlScope(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	clientPath := writeAdmissionRoutingClient(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	candidate := scopefixture.Candidate(request)
	candidate.Inspection.Environment = []string{"TMPDIR=/selected-provider", infraorigin.OriginEnvironment + "=old selected origin"}
	candidate.Inspection.Runtime.Environment = slices.Clone(candidate.Inspection.Environment)
	refused := errors.New("fixture ends at owner-routing boundary")
	calls := 0
	routing := admissionRoutingFunc(func(_ context.Context, actual *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, error) {
		calls++
		assertAdmissionRoutingScope(t, selected, clientPath)
		if actual != store || selected.Root != store.Root || selected.RootID != store.RootID {
			t.Fatal("admission routing substituted its borrowed target")
		}
		origin, found, err := infraorigin.ReadOrigin(selected.ControlEnvironment)
		if err != nil || !found || origin.RootID() != store.RootID {
			t.Fatal("selected old origin became routing authority")
		}
		return infradisposition.Disposition{}, refused
	})
	options := supervisorconfiguration.AdmissionOptions{Routing: routing, InitialExecutable: clientPath, Control: supervisorlaunchscope.OptionsForEnvironment(pueue.Options{}, []string{"TMPDIR=/captured-caller"})}
	client, err := PrepareContext(t.Context(), supervisorconfiguration.AdmissionSelection{}, options, store, candidate, "")
	if client != nil || !errors.Is(err, refused) || calls != 1 {
		t.Fatalf("private candidate bypassed routed preparation: calls=%d err=%v", calls, err)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed owner route staged local supervisor: %v", err)
	}
}

func assertAdmissionRoutingScope(t *testing.T, selected infralaunch.LaunchContext, clientPath string) {
	t.Helper()
	if selected.SupervisorExecutable != clientPath {
		t.Fatal("routing substituted the selected installed client")
	}
	if !slices.Contains(selected.ControlEnvironment, "TMPDIR=/selected-provider") || !slices.Contains(selected.MaintenanceEnvironment, "TMPDIR=/captured-caller") {
		t.Fatal("routing captured before candidate merge or replaced maintenance scope")
	}
}

func writeAdmissionRoutingClient(t *testing.T) string {
	t.Helper()
	path := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "pueue")
	supervisorfixtureexecutable.WriteExecutable(t, path, `#!/bin/sh
set -eu
case "${1-}" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  *) exit 64 ;;
esac
`)
	return supervisorfixturepaths.CanonicalPath(t, path)
}
