package collection

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectattempt"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// winnerProofFault counts and fails every proof of a record in one task
// directory, whether the caller names the record or the directory.
type winnerProofFault struct {
	faultfixture.BaseFaultInjector
	directory string
	proofs    int
}

func (f *winnerProofFault) OnDirBarrier(path string) error {
	if path != f.directory {
		return nil
	}
	f.proofs++
	return errors.New("injected task directory barrier failure")
}

func (f *winnerProofFault) OnPostLinkDirBarrier(path string) error {
	return f.OnDirBarrier(filepath.Dir(path))
}

// Collecting a task whose outcome is already published is a report of that
// outcome: it issues no proof and cannot fail on one. A caller that acts on
// the winner still gets no winner beside a failed proof.
func TestCollectReportsAPublishedOutcomeWithoutProvingIt(t *testing.T) {
	store, td, _ := testsupport.NewAppTestTask(t, true)
	t.Cleanup(func() { testsupport.CloseAppTestTask(t, store, td) })
	published, err := collectattempt.CollectAttemptContext(t.Context(), td, predicateref.FixturePredicateRef())
	if err != nil || published == nil {
		t.Fatalf("publication = %v, %v", published, err)
	}

	fault := &winnerProofFault{directory: td.Dir}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	reported, err := collectattempt.CollectAttemptContext(t.Context(), td, predicateref.FixturePredicateRef())
	if err != nil || reported == nil || !taskoutcome.CompareOutcomes(published, reported) || fault.proofs != 0 {
		t.Fatalf("report of a published outcome = %v, %v with %d proofs; want the outcome with no proof", reported, err, fault.proofs)
	}
	acted, cleanupErr, err := td.CollectContext(t.Context(), predicateref.FixturePredicateRef())
	if acted != nil || cleanupErr != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || fault.proofs != 1 {
		t.Fatalf("acting collection over an unproven outcome = %v, %v, %v with %d proofs; want uncertain durability from one proof", acted, cleanupErr, err, fault.proofs)
	}
}

// outcomePublicationFault fails the barrier that follows linking outcome.json,
// leaving the winner visible but unproven.
type outcomePublicationFault struct {
	faultfixture.BaseFaultInjector
	outcome string
	refused int
}

func (f *outcomePublicationFault) OnPostLinkDirBarrier(path string) error {
	if path != f.outcome {
		return nil
	}
	f.refused++
	return errors.New("injected outcome publication barrier failure")
}

// A collection whose own publication fails its barrier stops that pass: it
// does not recover the visible winner from the same pass's inspection, so no
// completion, payload or session release follows the failure. A separate
// collection then reports the visible winner without proving it.
func TestCollectStopsThePassOnAnUnprovenPublication(t *testing.T) {
	store, td, _ := testsupport.NewAppTestTask(t, true)
	t.Cleanup(func() { testsupport.CloseAppTestTask(t, store, td) })
	fault := &outcomePublicationFault{outcome: filepath.Join(td.Dir, "outcome.json")}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	options := CollectionOptions{Registry: predicate.Default}
	failed, err := CollectContext(t.Context(), store.Root, td, options)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.refused != 1 || failed.Completion != nil || failed.Inspection != nil || failed.Raw != nil {
		t.Fatalf("collection over an unproven publication = %+v, %v after %d refused barriers; want uncertain durability and no completion", failed, err, fault.refused)
	}
	reported, err := CollectContext(t.Context(), store.Root, td, options)
	if err != nil || reported.Completion == nil || reported.Completion.Outcome == nil || fault.refused != 1 {
		t.Fatalf("later collection = %+v, %v after %d refused barriers; want the visible winner reported", reported, err, fault.refused)
	}
}
