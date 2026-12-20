package journaltest

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RequireProofBeforeEffect runs act twice: once with the proof barrier of
// dir failing, where it must report uncertain durability and leave effect
// unwritten, and once with the barrier recovered, where it must succeed.
// allowed barriers of dir pass first: opening a journal for writing issues
// one of its own before any record is proven.
func RequireProofBeforeEffect(t *testing.T, store *taskdir.Store, dir string, allowed int, effect string, act func() error) {
	t.Helper()
	_, err := WithInjectedBarriers(t, store, &Barriers{FailDir: dir, FailAfter: allowed}, act)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("acting over an unproven record = %v, want uncertain durability", err)
	}
	if _, statErr := os.Stat(effect); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("effect %s exists after a failed proof: %v", filepath.Base(effect), statErr)
	}
	if _, err = WithBarriers(t, store, "", act); err != nil {
		t.Fatalf("retry after the barrier recovered: %v", err)
	}
	if _, statErr := os.Stat(effect); statErr != nil {
		t.Fatalf("retry did not write %s: %v", filepath.Base(effect), statErr)
	}
}

// RequireProvenReplay checks a failed proof and the classified retry.
func RequireProvenReplay(t *testing.T, store *taskdir.Store, dir string, consumed error, claim func() (bool, error)) {
	t.Helper()
	var permitted bool
	replay := func() (err error) {
		permitted, err = claim()
		return err
	}
	_, err := WithBarriers(t, store, dir, replay)
	if permitted || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, consumed) {
		t.Fatalf("replay over an unproven guard = permit %t, %v; want uncertain durability and no classification", permitted, err)
	}
	_, err = WithBarriers(t, store, "", replay)
	if permitted || !errors.Is(err, consumed) {
		t.Fatalf("replay over the proven guard = permit %t, %v; want %v", permitted, err, consumed)
	}
}

// RequireVerdictOnlyOnceProven runs call with the fail-th proof of dir
// failing and requires that failed proof alone, never verdict beside it;
// with the fault cleared, the proven retry must return verdict.
func RequireVerdictOnlyOnceProven(t *testing.T, store *taskdir.Store, dir string, fail int, verdict error, call func() error) {
	t.Helper()
	fault := &NthProof{Dir: dir, Fail: fail}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := call()
	store.SetFaultInjector(nil)
	if fault.Seen() < fail || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, verdict) {
		t.Fatalf("verdict over an unproven read = %v after %d proofs; want uncertain durability alone", err, fault.Seen())
	}
	if err = call(); !errors.Is(err, verdict) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("verdict over the proven read = %v; want %v", err, verdict)
	}
}
