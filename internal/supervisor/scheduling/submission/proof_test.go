package submission_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	scheduletoken "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/internal/receipt"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type provenGateFixture struct {
	owner  controlfixture.ParentMigrationFixture
	client *pueue.Client
	adds   *atomic.Int32
	base   string
}

// newProvenGateFixture publishes a settled generation with its scheduling
// receipt, so the real gate accepts until a barrier fault is injected.
func newProvenGateFixture(t *testing.T) provenGateFixture {
	t.Helper()
	f, saved := supervisorroutefixture.NewWarmContinuationFixture(t)
	source := strings.Replace(controlfixture.ParentMigrationClient, "  *) exit 64 ;;", "  add) printf '%s\\n' 7 ;;\n  enqueue) ;;\n  *) exit 64 ;;", 1)
	if err := os.WriteFile(f.Target.ClientExecutable, []byte(source), 0o700); err != nil {
		t.Fatal(err)
	}
	adds := &atomic.Int32{}
	f.Options.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage == "started" && slices.Contains(event.Argv, "add") && !slices.Contains(event.Argv, "--help") {
			adds.Add(1)
		}
	}
	client, err := (supervisorcontrol.ControlRuntime{Options: f.Options}).PrepareContinuation(t.Context(), f.Store, saved)
	if err != nil || client == nil || client.RuntimeBinding() != f.Target {
		t.Fatalf("bind settled generation: client=%t err=%v", client != nil, err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	capability := pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true}
	if err = scheduletoken.Publish(f.Store.Root, client.RuntimeBinding(), capability); err != nil {
		t.Fatal(err)
	}
	if _, err = submission.SubmissionGate(f.Store.Root)(t.Context(), client.RuntimeBinding()); err != nil {
		t.Fatalf("settled generation did not pass its gate: %v", err)
	}
	return provenGateFixture{owner: f, client: client, adds: adds, base: filepath.Dir(f.Target.ConfigPath)}
}

// Task records are created on the gate's answer, so admission creation runs
// only after the private records the gate accepted are proven durable.
func TestAdmissionCreationRequiresAProvenSubmissionGate(t *testing.T) {
	f := newProvenGateFixture(t)
	root, binding := f.owner.Store.Root, f.client.RuntimeBinding()
	created := 0
	create := func(context.Context) error {
		created++
		return nil
	}
	restore := generationfixture.FailPrivateSupervisorBarrier(t, f.base)
	err := supervisorscheduling.WithAdmissionCreation(t.Context(), root, f.client.Binding(), binding, create)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || created != 0 {
		t.Fatalf("admission creation over an unproven gate: created=%d err=%v", created, err)
	}
	restore()
	if err = supervisorscheduling.WithAdmissionCreation(t.Context(), root, f.client.Binding(), binding, create); err != nil || created != 1 {
		t.Fatalf("admission creation after the proof succeeds: created=%d err=%v", created, err)
	}
}

// The supervisor's own gate entry runs under a separately acquired lease, so
// it proves again before a queue row is added or a permit consumed. This is
// the staged entry production dispatch uses.
func TestSubmissionRequiresAProvenSubmissionGate(t *testing.T) {
	f := newProvenGateFixture(t)
	real := upgradeRealGateFixture{owner: f.owner, client: f.client, adds: f.adds}
	permit, td, launch := prepareRealGateUpgradeSubmission(t, real)
	gate := submission.SubmissionGate(f.owner.Store.Root)
	commits := 0
	commit := func(queueobservation.Observation) error {
		commits++
		return nil
	}
	restore := generationfixture.FailPrivateSupervisorBarrier(t, f.base)
	_, err := f.client.SubmitStagedWithGate(t.Context(), permit, launch, gate, commit)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || f.adds.Load() != 0 || commits != 0 || permit.IsConsumed() {
		t.Fatalf("submission over an unproven gate: adds=%d commits=%d consumed=%t err=%v", f.adds.Load(), commits, permit.IsConsumed(), err)
	}
	// The marker means an add may have started, so a failed gate leaves
	// none and the task stays free to submit.
	if _, readErr := td.ReadSubmission(); !task.RecordAbsent(readErr) {
		t.Fatalf("submission record after a failed gate = %v, want absent", readErr)
	}
	restore()
	// The failed attempt strands nothing: its reservation is released and
	// the same task reserved again, as a later dispatch of it does.
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	permit, err = td.ReserveSubmissionContext(t.Context(), f.client.Binding())
	if err != nil {
		t.Fatalf("reserving the task again after a failed gate: %v", err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	if _, err = f.client.SubmitStagedWithGate(t.Context(), permit, launch, gate, commit); err != nil || f.adds.Load() != 1 || commits != 1 {
		t.Fatalf("submission after the proof succeeds: adds=%d commits=%d err=%v", f.adds.Load(), commits, err)
	}
	if _, readErr := td.ReadSubmission(); readErr != nil {
		t.Fatalf("submission record after the add = %v", readErr)
	}
}

// A refusing gate decides from what is absent or mismatched, so it never
// reaches the barrier: the refusal keeps its own class while the barrier fails.
func TestRefusingSubmissionGateIssuesNoBarrier(t *testing.T) {
	f := newProvenGateFixture(t)
	root := f.owner.Store.Root
	gate := submission.SubmissionGate(root)
	generationfixture.FailPrivateSupervisorBarrier(t, f.base)
	_, err := gate(t.Context(), f.owner.Legacy)
	if !errors.Is(err, pueue.ErrPrivateSupervisorSubmissionIncomplete) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("gate for an unpublished generation = %v, want a refusal without a barrier", err)
	}
	created := false
	err = supervisorscheduling.WithAdmissionCreation(t.Context(), root, f.owner.Legacy, f.owner.Legacy, func(context.Context) error {
		created = true
		return nil
	})
	if !errors.Is(err, pueue.ErrPrivateSupervisorSubmissionIncomplete) || errors.Is(err, prooferr.ErrUncertainDurability) || created {
		t.Fatalf("refused admission creation: created=%t err=%v", created, err)
	}
}
