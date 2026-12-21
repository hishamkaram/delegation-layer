package lifetimeread_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// A control lifetime proves the records it read durable by repeating its own
// control directory barrier, and reports a failed barrier as uncertain
// durability, so replay and recovery never act on records a crash could
// remove. A lifetime without records has nothing to prove and no barrier.
func TestControlLifetimeProvesEvidenceThroughItsDirectoryBarrier(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	operationID := strings.Repeat("e", 32)
	control, err := store.OpenInspection(operationID, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	deadline := time.Now().UTC().Add(time.Hour)
	lifetime, err := taskdir.NewControlLifetime(control, store.RootID, operationID, lifetimerecord.LifetimeOwnerInspection,
		taskdigest.ComputeSHA256([]byte("control-lifetime-owner")), deadline)
	testassert.Must(t, err)

	directory := filepath.Join(store.Root, "inspections", operationID)
	observed := &prooffixture.DirectoryBarrier{}
	store.SetFaultInjector(observed)
	_, err = lifetime.LoadDurableLifetimeEvidenceContext(t.Context(), lifetimeread.AcceptLifetimeEvidence)
	store.SetFaultInjector(nil)
	if err != nil || len(observed.Barriers()) != 0 {
		t.Fatalf("empty lifetime proof = %v with barriers %v, want no barrier", err, observed.Barriers())
	}

	_, err = lifetime.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "control-proof-plan", BootID: "control-proof-boot", Deadline: deadline,
	})
	testassert.Must(t, err)
	observed = &prooffixture.DirectoryBarrier{}
	store.SetFaultInjector(observed)
	proof, err := lifetime.LoadDurableLifetimeEvidenceContext(t.Context(), lifetimeread.AcceptLifetimeEvidence)
	store.SetFaultInjector(nil)
	evidence, requireErr := proof.Require()
	if err != nil || requireErr != nil || evidence.Intent == nil {
		t.Fatalf("lifetime proof = %+v, %v/%v, want the recorded intent", evidence, err, requireErr)
	}
	if !slices.Equal(observed.Barriers(), []string{directory}) {
		t.Fatalf("barriers = %v, want one barrier of the control directory %q", observed.Barriers(), directory)
	}

	// Evidence the caller refuses, such as a closure still pending, is
	// returned as that refusal without spending a barrier.
	pending := errors.New("closure still pending")
	observed = prooffixture.FailDirectory(directory)
	store.SetFaultInjector(observed)
	proof, err = lifetime.LoadDurableLifetimeEvidenceContext(t.Context(), func(lifetimeclosure.LifetimeEvidence) error { return pending })
	store.SetFaultInjector(nil)
	if _, requireErr = proof.Require(); !errors.Is(err, pending) || !errors.Is(requireErr, task.ErrInvalidPermit) || len(observed.Barriers()) != 0 {
		t.Fatalf("refused evidence = %v, %v with barriers %v; want the refusal, no proof and no barrier", err, requireErr, observed.Barriers())
	}

	store.SetFaultInjector(prooffixture.FailDirectory(directory))
	proof, err = lifetime.LoadDurableLifetimeEvidenceContext(t.Context(), lifetimeread.AcceptLifetimeEvidence)
	store.SetFaultInjector(nil)
	if _, requireErr = proof.Require(); !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(requireErr, task.ErrInvalidPermit) {
		t.Fatalf("proof with a failed barrier = %v, %v; want uncertain durability and no proof", err, requireErr)
	}
}
