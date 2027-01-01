package prooferr_test

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestJoinOutcomeScopesOnlyDisputedRecordCauses(t *testing.T) {
	missing := &fs.PathError{Op: "open", Path: "winner", Err: syscall.ENOENT}
	ioFailure := &fs.PathError{Op: "read", Path: "winner", Err: syscall.EIO}
	observation := prooferr.RecordObservation(errors.Join(missing, syscall.ELOOP, ioFailure))
	if !errors.Is(observation, missing) || prooferr.RecordObservation(nil) != nil {
		t.Fatal("observation changed a proven read")
	}
	got := prooferr.JoinOutcome(observation, prooferr.ErrUncertainDurability, task.ErrStageCleanup, task.ErrRequestConflict)
	if errors.Is(got, fs.ErrNotExist) || errors.Is(got, syscall.ELOOP) || errors.Is(got, task.ErrRequestConflict) {
		t.Fatalf("disputed input escaped: %v", got)
	}
	if !errors.Is(got, ioFailure) || !errors.Is(got, task.ErrStageCleanup) || !errors.Is(got, prooferr.ErrUncertainDurability) ||
		!strings.Contains(got.Error(), missing.Error()) {
		t.Fatalf("lost independent failure or diagnostic: %v", got)
	}
	independent := prooferr.JoinOutcome(got, missing, syscall.ELOOP)
	if !errors.Is(independent, missing) || !errors.Is(independent, syscall.ELOOP) {
		t.Fatalf("lost external fault: %v", independent)
	}
}

func TestVerdictsKeepDistinctLeafIdentity(t *testing.T) {
	a, b := prooferr.NewVerdict("same"), prooferr.NewVerdict("same")
	if errors.Is(a, b) || errors.Unwrap(a) != nil || !errors.Is(prooferr.JoinOutcome(nil, a), a) {
		t.Fatal("verdict lost unique leaf identity")
	}
	if prooferr.JoinOutcome(nil, nil) != nil {
		t.Fatal("nil causes became an error")
	}
}

func TestClassifyProjectsNestedVerdictsBesideFailedProof(t *testing.T) {
	ioFailure := &fs.PathError{Op: "read", Path: "record", Err: syscall.EIO}
	disputed := fmt.Errorf("readback: %w: %w", taskfault.ErrIdentityMismatch, ioFailure)
	barrier := fmt.Errorf("%w: %w", prooferr.ErrUncertainDurability, fs.ErrNotExist)
	for _, causes := range [][]error{{disputed, barrier}, {barrier, disputed}} {
		got := prooferr.Classify(task.ErrEvidenceFault, errors.Join(causes...))
		if errors.Is(got, taskfault.ErrIdentityMismatch) || errors.Is(got, task.ErrEvidenceFault) {
			t.Errorf("unproven verdict escaped: %v", got)
		}
		if !errors.Is(got, prooferr.ErrUncertainDurability) || !errors.Is(got, fs.ErrNotExist) ||
			!errors.Is(got, ioFailure) || !strings.Contains(got.Error(), disputed.Error()) {
			t.Errorf("lost proof, native identity or diagnostics: %v", got)
		}
	}
}

var (
	errClassifyClass = errors.New("protected class")
	errClassifyCause = errors.New("independent cause")
)

func TestClassifyAttachesTheClassOnlyBesideAProvenCause(t *testing.T) {
	uncertain := fmt.Errorf("%w: barrier: %w", prooferr.ErrUncertainDurability, fs.ErrNotExist)
	cases := []struct {
		name      string
		causes    []error
		wantClass bool
		wantCause []error
	}{
		{name: "no cause", wantClass: true},
		{name: "only nil causes", causes: []error{nil, nil}, wantClass: true},
		{name: "independent cause", causes: []error{nil, errClassifyCause}, wantClass: true, wantCause: []error{errClassifyCause}},
		{name: "failed proof", causes: []error{uncertain}, wantCause: []error{prooferr.ErrUncertainDurability, fs.ErrNotExist}},
		{name: "failed proof beside an independent cause", causes: []error{errClassifyCause, nil, uncertain}, wantCause: []error{errClassifyCause, prooferr.ErrUncertainDurability}},
		{name: "failed proof nested in a wrapper", causes: []error{fmt.Errorf("read: %w", errors.Join(errClassifyCause, uncertain))}, wantCause: []error{errClassifyCause, prooferr.ErrUncertainDurability}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := prooferr.Classify(errClassifyClass, tc.causes...)
			if err == nil {
				t.Fatal("classification returned no error")
			}
			if got := errors.Is(err, errClassifyClass); got != tc.wantClass {
				t.Fatalf("prooferr.Classify(...) = %v; carries the class = %t, want %t", err, got, tc.wantClass)
			}
			for _, cause := range tc.wantCause {
				if !errors.Is(err, cause) {
					t.Fatalf("prooferr.Classify(...) = %v; lost cause %v", err, cause)
				}
			}
		})
	}
}

func TestDecisionIsNeverDecidesBesideAFailedProof(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil},
		{name: "other class", err: errClassifyCause},
		{name: "class", err: fmt.Errorf("refused: %w", errClassifyClass), want: true},
		{name: "class beside a failed proof", err: errors.Join(errClassifyClass, prooferr.ErrUncertainDurability)},
		{name: "failed proof alone", err: prooferr.ErrUncertainDurability},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := prooferr.DecisionIs(tc.err, errClassifyClass); got != tc.want {
				t.Fatalf("prooferr.DecisionIs(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}

// uncertainAbsenceError is a failed proof whose only leaf cause is an absence, so
// only the explicit veto keeps it from reading as an absent record.
type uncertainAbsenceError struct{}

func (uncertainAbsenceError) Error() string        { return "uncertain absence" }
func (uncertainAbsenceError) Is(target error) bool { return target == prooferr.ErrUncertainDurability }
func (uncertainAbsenceError) Unwrap() error        { return fs.ErrNotExist }

func TestRecordAbsentNeverReadsAFailedProofAsAbsence(t *testing.T) {
	if !task.RecordAbsent(fmt.Errorf("open: %w", fs.ErrNotExist)) {
		t.Fatal("a direct absence is not an absent record")
	}
	if task.RecordAbsent(uncertainAbsenceError{}) {
		t.Fatal("a failed proof whose cause is an absence read as an absent record")
	}
	if task.RecordAbsent(fmt.Errorf("%w: %w", prooferr.ErrUncertainDurability, fs.ErrNotExist)) {
		t.Fatal("a failed proof joined with an absence read as an absent record")
	}
}

func TestJoinOutcomeKeepsProofFailureWhenOnlyWrappedCauseIsDisputed(t *testing.T) {
	got := prooferr.JoinOutcome(prooferr.RecordObservation(uncertainAbsenceError{}))
	if !errors.Is(got, prooferr.ErrUncertainDurability) || errors.Is(got, fs.ErrNotExist) ||
		!strings.Contains(got.Error(), "uncertain absence") {
		t.Fatalf("uncertainty was decided or lost: %v", got)
	}
}

// A class that only stands on a cause is no second cause, so a reader of every
// leaf sees the cause alone and still finds what stands beside it.
func TestWithClassAddsNoCause(t *testing.T) {
	outer := errors.New("outer class")
	err := prooferr.WithClass(outer, fmt.Errorf("context: %w", prooferr.WithClass(errClassifyClass, errClassifyCause)))
	if !errors.Is(err, outer) || !errors.Is(err, errClassifyClass) || !errors.Is(err, errClassifyCause) || !prooferr.DecisionIs(err, errClassifyClass) {
		t.Fatalf("lost a class or the cause: %v", err)
	}
	if want := "outer class: context: protected class: independent cause"; err.Error() != want {
		t.Fatalf("text %q, want %q", err, want)
	}
	if !prooferr.Explains(errClassifyCause, err) {
		t.Fatal("the cause does not explain its own classification")
	}
	for name, mixed := range map[string]error{
		"another fault":    errors.Join(err, syscall.EIO),
		"detail of class":  errors.Join(err, fmt.Errorf("%w: other detail", outer)),
		"fault underneath": prooferr.WithClass(outer, errors.Join(errClassifyCause, syscall.EIO)),
	} {
		if prooferr.Explains(errClassifyCause, mixed) {
			t.Errorf("%s: the cause hides what stands beside it", name)
		}
	}
	if disputed := prooferr.WithClass(outer, prooferr.ErrUncertainDurability); prooferr.DecisionIs(disputed, outer) {
		t.Error("a failed proof was decided as the class")
	}
}
