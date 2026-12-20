package classify

import (
	"context"
	"errors"
	"fmt"
	"os"

	"example.test/fixture/internal/task/recordfault"

	"example.test/fixture/internal/task/prooferr"

	"example.test/fixture/internal/pueue"
	tdtask "example.test/fixture/internal/task"
	"example.test/fixture/internal/taskdir"
)

// classifiedCompare is the corrected private_upgrade.go twin.
func classifiedCompare(base string) error {
	writeErr := publishBridge(base)
	if readErr := validate(base); readErr != nil {
		return prooferr.Classify(pueue.ErrBinding, writeErr, readErr)
	}
	return writeErr
}

// sentinelsOnly composes classes and nil, no dynamic cause and no U.
func sentinelsOnly() error {
	return errors.Join(fmt.Errorf("%w: %w", pueue.ErrBinding, tdtask.ErrRequestConflict), errors.Join(tdtask.ErrEvidenceFault, tdtask.ErrUnlistedVerdict, nil))
}

// singleWrap wraps one class and formats the cause without wrapping it.
func singleWrap(err error) error {
	return fmt.Errorf("%w: lock %v", tdtask.ErrRequestConflict, err)
}

// unclassified joins dynamic errors without a class.
func unclassified(base string) error {
	return errors.Join(validate(base), publishBridge(base))
}

// decided uses the owner's predicates; a U check is no class decision.
func decided(ctx context.Context, dir *taskdir.ControlDir) (bool, bool, bool) {
	err := dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return nil })
	return tdtask.RecordAbsent(err), prooferr.DecisionIs(err, tdtask.ErrRequestConflict), errors.Is(err, prooferr.ErrUncertainDurability)
}

// fileAbsent decides absence of a plain file, not a store record.
func fileAbsent(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

func eitherFileAbsent(path string, follow bool) bool {
	var err error
	if follow {
		_, err = os.Stat(path)
	} else {
		_, err = os.Lstat(path)
	}
	return errors.Is(err, os.ErrNotExist)
}

func nestedFileAbsent(path string) bool {
	return func() bool {
		_, err := os.Stat(path)
		return errors.Is(err, os.ErrNotExist)
	}()
}

// stageWrap is the annotateTaskCreationError pattern: one %w and no
// protected class.
func stageWrap(stage string, err error) error {
	return fmt.Errorf("%s: %w", stage, err)
}

// classlessLiteral carries only unprotected errors beside its cause.
func classlessLiteral(cause error) error {
	return errors.Join(cause, &factError{Cause: errors.New("detail")}, &factError{Cause: prooferr.ErrUncertainDurability})
}

// literalAlone composes a class literal only with another class.
func literalAlone() error {
	return errors.Join(tdtask.ErrRequestConflict, &factError{Cause: tdtask.ErrEvidenceFault})
}

// rootAbsent decides absence of a plain os.Root open.
func rootAbsent(root *os.Root, name string) bool {
	var err error
	_, err = root.Open(name)
	return errors.Is(err, os.ErrNotExist)
}

// reassignedAbsent decides absence of the plain open that last set err.
func reassignedAbsent(ctx context.Context, dir *taskdir.ControlDir, path string) bool {
	err := dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return nil })
	if err != nil {
		return false
	}
	_, err = os.Open(path)
	return errors.Is(err, os.ErrNotExist)
}

// busyOnly decides every leaf cause against sentinels; a U leaf matches
// none, so the decision excludes U.
func busyOnly(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, tdtask.ErrRequestConflict) || prooferr.DecisionIs(cause, pueue.ErrBinding)
	})
}

// busyCause is used only as a leaf predicate.
func busyCause(cause error) bool {
	return errors.Is(cause, pueue.ErrBinding) || errors.Is(cause, tdtask.ErrEvidenceFault)
}

func namedLeaf(err error) bool {
	return prooferr.AllErrorCauses(err, busyCause)
}

// labeledAbsence is the accepted form where a reader labels absence with
// its own class, which RecordAbsent rejects: DecisionIs still vetoes U. Its
// raw errors.Is twin is rawAbsence.
func labeledAbsence(ctx context.Context, dir *taskdir.ControlDir) bool {
	err := dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return os.ErrNotExist })
	return prooferr.DecisionIs(err, os.ErrNotExist)
}

// initClassified classifies at package initialization.
var initClassified = prooferr.Classify(tdtask.ErrEvidenceFault, errors.New("init"))

// aliasDecided decides an aliased class through the owner predicate.
func aliasDecided(err error) bool {
	target := tdtask.ErrRequestConflict
	return prooferr.DecisionIs(err, target)
}

// candidatesDecided is the corrected classifyCode loop.
func candidatesDecided(err error) bool {
	for _, candidate := range []error{tdtask.ErrRequestConflict, recordfault.ErrIdentityMismatch} {
		if prooferr.DecisionIs(err, candidate) {
			return true
		}
	}
	return false
}

// uncertainOnly decides U itself from a collection; U is no class.
func uncertainOnly(err error) bool {
	for _, candidate := range []error{prooferr.ErrUncertainDurability, os.ErrClosed} {
		if errors.Is(err, candidate) {
			return true
		}
	}
	return false
}

// rangedSentinels composes beside classes of a known collection only.
func rangedSentinels() error {
	for _, err := range []error{recordfault.ErrIdentityMismatch, nil} {
		return errors.Join(tdtask.ErrEvidenceFault, err)
	}
	return nil
}

// rangedParameterClassified classifies each error of an unknown collection.
func rangedParameterClassified(errs []error) error {
	for _, err := range errs {
		return prooferr.Classify(tdtask.ErrEvidenceFault, err)
	}
	return nil
}

// decideThroughDecisionValue decides a class through a local DecisionIs value.
func decideThroughDecisionValue(err error) bool {
	is := prooferr.DecisionIs
	return is(err, tdtask.ErrEvidenceFault)
}

// wrappedClassified classifies a wrapped class with its dynamic cause.
func wrappedClassified(base string) error {
	return prooferr.Classify(recordfault.ErrIdentityMismatch, fmt.Errorf("owner moved: %w", validate(base)))
}

// wrappedBesideSentinel joins a wrapped class beside another sentinel only.
func wrappedBesideSentinel() error {
	return errors.Join(fmt.Errorf("%w: owner moved", recordfault.ErrIdentityMismatch), os.ErrClosed)
}

// starWidthSentinels wraps only sentinels; the * width consumes a number.
func starWidthSentinels() error {
	return fmt.Errorf("%*w %w", 1, tdtask.ErrRequestConflict, tdtask.ErrEvidenceFault)
}

// variadicSentinels joins sentinels spread from one literal.
func variadicSentinels() error {
	return errors.Join([]error{tdtask.ErrEvidenceFault, tdtask.ErrRequestConflict}...)
}

func convertedClassified(err error) bool {
	return prooferr.DecisionIs(err, error(tdtask.ErrEvidenceFault))
}

// The only wrapped errors are unprotected. The class is formatted as text.
func sparseClassAsText(err error) error {
	args := []any{3: tdtask.ErrEvidenceFault, os.ErrClosed, 0: err}
	return fmt.Errorf("%[4]v: %[5]w: %[1]w", args...)
}

func reassignedSentinels() error {
	for _, candidate := range []error{os.ErrClosed} {
		candidate = os.ErrInvalid
		return errors.Join(tdtask.ErrEvidenceFault, candidate)
	}
	return nil
}

var fixedErr = errors.New("fixed")

func packageSentinel() error {
	return errors.Join(tdtask.ErrEvidenceFault, fixedErr)
}

func classifiedWithCleanup(err, cleanup error) error {
	return prooferr.JoinOutcome(prooferr.Classify(tdtask.ErrEvidenceFault, err), cleanup)
}
