// Package classify holds classify fixtures that must be flagged.
package classify

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"example.test/fixture/internal/task/recordfault"

	"example.test/fixture/internal/task/prooferr"

	"example.test/fixture/internal/pueue"
	tdtask "example.test/fixture/internal/task"
	"example.test/fixture/internal/taskdir"
)

// writeThenCompare is the private_upgrade.go pattern: a dynamic write
// error joined with the binding class through a facade re-export.
func writeThenCompare(base string) error {
	writeErr := publishBridge(base)
	if readErr := validate(base); readErr != nil {
		return errors.Join(writeErr, readErr, pueue.ErrBinding) // want "classify/compose protocol.ErrBinding composed beside dynamic writeErr outside prooferr.Classify"
	}
	return writeErr
}

// multiWrap wraps a request conflict and a transaction failure together.
func multiWrap(ctx context.Context, dir *taskdir.ControlDir) error {
	if err := dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return nil }); err != nil {
		return fmt.Errorf("%w: winner differs: %w", tdtask.ErrRequestConflict, err) // want "classify/compose task.ErrRequestConflict composed beside dynamic err outside prooferr.Classify"
	}
	return nil
}

// callOperand composes a class beside a call result.
func callOperand(base string) error {
	return errors.Join(recordfault.ErrIdentityMismatch, validate(base)) // want "classify/compose recordfault.ErrIdentityMismatch composed beside dynamic validate(base) outside prooferr.Classify"
}

// rawConflict decides a conflict directly.
func rawConflict(ctx context.Context, dir *taskdir.ControlDir) bool {
	err := dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return tdtask.ErrRequestConflict }) // want
	return errors.Is(err, tdtask.ErrRequestConflict)                                                       // want "classify/decide errors.Is decides task.ErrRequestConflict outside prooferr.DecisionIs"
}

// rejectedFirst rejects uncertainty by hand; the owner predicate is still
// required.
func rejectedFirst(err error) bool {
	return !errors.Is(err, prooferr.ErrUncertainDurability) && errors.Is(err, pueue.ErrBinding) // want "classify/decide errors.Is decides protocol.ErrBinding outside prooferr.DecisionIs"
}

// rawAbsence decides absence of a store read.
func rawAbsence(ctx context.Context, dir *taskdir.ControlDir) bool {
	err := dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return os.ErrNotExist })
	return errors.Is(err, os.ErrNotExist) // want "classify/decide errors.Is decides os.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

func branchAbsence(ctx context.Context, dir *taskdir.ControlDir, fromRecord bool, path string) bool {
	var err error
	if fromRecord {
		err = dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
			var record string
			return tx.Read("record.json", &record)
		})
	} else {
		_, err = os.Stat(path)
	}
	return errors.Is(err, os.ErrNotExist) // want "classify/decide errors.Is decides os.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

func conditionalPlainOverwrite(err error, overwrite bool, path string) bool {
	if overwrite {
		_, err = os.Stat(path)
	}
	return errors.Is(err, os.ErrNotExist) // want "classify/decide errors.Is decides os.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

func rangeOverwritesPlain(path string, incoming []error) bool {
	_, err := os.Stat(path)
	for _, err = range incoming {
		if err != nil {
			break
		}
	}
	return errors.Is(err, os.ErrNotExist) // want "classify/decide errors.Is decides os.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

func capturedOverwrite(path string, incoming error) bool {
	_, err := os.Stat(path)
	func() { err = incoming }()
	return errors.Is(err, os.ErrNotExist) // want "classify/decide errors.Is decides os.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

// directAbsence decides absence of a store call's result.
func directAbsence(ctx context.Context, dir *taskdir.ControlDir) bool {
	return errors.Is(dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return nil }), fs.ErrNotExist) // want "classify/decide errors.Is decides fs.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

// publishBridge publishes and proves one record.
func publishBridge(base string) error {
	if base == "" {
		return fmt.Errorf("%w: publish barrier", prooferr.ErrUncertainDurability)
	}
	return nil
}

func validate(base string) error {
	if base == "" {
		return errors.New("empty base")
	}
	return nil
}

// factError carries a protected class in a field.
type factError struct{ Cause error }

func (e *factError) Error() string { return e.Cause.Error() }

// literalClass is the control_fact.go:20 shape: the class rides in a typed
// error literal beside a dynamic cause.
func literalClass(cause error) error {
	return errors.Join(cause, &factError{Cause: tdtask.ErrEvidenceFault}) // want "classify/compose task.ErrEvidenceFault composed beside dynamic cause outside prooferr.Classify"
}

// paramAbsence decides absence of an error a caller may have read from a
// record store.
func paramAbsence(err error) bool {
	return errors.Is(err, os.ErrNotExist) // want "classify/decide errors.Is decides os.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

// wrappedAbsence decides absence of a wrapped plain-file error.
func wrappedAbsence(path string) bool {
	_, err := os.Stat(path)
	err = fmt.Errorf("stat %s: %w", path, err)
	return errors.Is(err, os.ErrNotExist) // want "classify/decide errors.Is decides os.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

// laterPlain decides absence of a store read; a plain open after the
// decision does not change what was decided.
func laterPlain(ctx context.Context, dir *taskdir.ControlDir, path string) bool {
	err := dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return nil })
	missing := errors.Is(err, os.ErrNotExist) // want "classify/decide errors.Is decides os.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
	_, err = os.Open(path)
	return missing && err == nil
}

// uncertainLeaf admits U as a leaf, so every cause may be uncertain.
func uncertainLeaf(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, prooferr.ErrUncertainDurability) || errors.Is(cause, tdtask.ErrRequestConflict) // want "classify/decide errors.Is decides task.ErrRequestConflict outside prooferr.DecisionIs"
	})
}

// negatedLeaf matches U leaves too.
func negatedLeaf(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return !errors.Is(cause, tdtask.ErrRequestConflict) // want "classify/decide errors.Is decides task.ErrRequestConflict outside prooferr.DecisionIs"
	})
}

// sharedLeaf is a leaf predicate that is also called directly.
func sharedLeaf(cause error) bool {
	return errors.Is(cause, pueue.ErrBinding) // want "classify/decide errors.Is decides protocol.ErrBinding outside prooferr.DecisionIs"
}

func sharedLeafUses(err error) bool {
	return prooferr.AllErrorCauses(err, sharedLeaf) || sharedLeaf(err)
}

// besideU composes a class beside an explicit U.
func besideU() error {
	return errors.Join(tdtask.ErrEvidenceFault, prooferr.ErrUncertainDurability) // want "classify/compose task.ErrEvidenceFault composed beside dynamic prooferr.ErrUncertainDurability outside prooferr.Classify"
}

// wrapBesideU wraps a class and U together.
func wrapBesideU() error {
	return fmt.Errorf("%w: %w", tdtask.ErrRequestConflict, prooferr.ErrUncertainDurability) // want "classify/compose task.ErrRequestConflict composed beside dynamic prooferr.ErrUncertainDurability outside prooferr.Classify"
}

// literalBesideU composes a class literal beside U.
func literalBesideU() error {
	return errors.Join(prooferr.ErrUncertainDurability, &factError{Cause: tdtask.ErrEvidenceFault}) // want "classify/compose task.ErrEvidenceFault composed beside dynamic prooferr.ErrUncertainDurability outside prooferr.Classify"
}

// initVerdict composes at package initialization.
var initVerdict = errors.Join(tdtask.ErrEvidenceFault, errors.New("init")) // want "classify/compose task.ErrEvidenceFault composed beside dynamic errors.New(\"init\") outside prooferr.Classify"

// aliasCompose composes a class through a local alias.
func aliasCompose(base string) error {
	cause := recordfault.ErrIdentityMismatch
	return errors.Join(cause, validate(base)) // want "classify/compose recordfault.ErrIdentityMismatch composed beside dynamic validate(base) outside prooferr.Classify"
}

// aliasDecide decides a class through a local alias.
func aliasDecide(err error) bool {
	target := tdtask.ErrRequestConflict
	return errors.Is(err, target) // want "classify/decide errors.Is decides task.ErrRequestConflict outside prooferr.DecisionIs"
}

// candidates is the classifyCode loop (M09): classes iterated from a literal.
func candidates(err error) bool {
	for _, candidate := range []error{tdtask.ErrRequestConflict, os.ErrClosed, recordfault.ErrIdentityMismatch} {
		if errors.Is(err, candidate) { // want "classify/decide errors.Is decides task.ErrRequestConflict outside prooferr.DecisionIs" "classify/decide errors.Is decides recordfault.ErrIdentityMismatch outside prooferr.DecisionIs"
			return true
		}
	}
	return false
}

var verdictClasses = []error{tdtask.ErrEvidenceFault}

// packageCandidates iterates classes held by a package variable.
func packageCandidates(err error) bool {
	for _, candidate := range verdictClasses {
		if errors.Is(err, candidate) { // want "classify/decide errors.Is decides task.ErrEvidenceFault outside prooferr.DecisionIs"
			return true
		}
	}
	return false
}

// mapCandidates iterates classes held as map keys in a local variable.
func mapCandidates(err error) int {
	codes := map[error]int{tdtask.ErrRequestConflict: 2}
	for class, code := range codes {
		if errors.Is(err, class) { // want "classify/decide errors.Is decides task.ErrRequestConflict outside prooferr.DecisionIs"
			return code
		}
	}
	return 0
}

// rangedParameter composes beside each error of an unknown collection.
func rangedParameter(errs []error) error {
	for _, err := range errs {
		return errors.Join(tdtask.ErrEvidenceFault, err) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
	}
	return nil
}

// rangedMixed ranges over a literal with a dynamic element.
func rangedMixed(base string) error {
	for _, err := range []error{recordfault.ErrIdentityMismatch, validate(base)} {
		return errors.Join(tdtask.ErrEvidenceFault, err) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
	}
	return nil
}

// rangedValues binds map values, not the class keys, beside a class.
func rangedValues(base string) error {
	causes := map[error]error{tdtask.ErrRequestConflict: validate(base)}
	for _, cause := range causes {
		return errors.Join(tdtask.ErrEvidenceFault, cause) // want "classify/compose task.ErrEvidenceFault composed beside dynamic cause outside prooferr.Classify"
	}
	return nil
}

// decideThroughValue decides a class through a local errors.Is value.
func decideThroughValue(err error) bool {
	is := errors.Is
	return is(err, tdtask.ErrEvidenceFault) // want "classify/decide errors.Is decides task.ErrEvidenceFault outside prooferr.DecisionIs"
}

// wrappedBesideDynamic joins a class wrapped with a message beside dynamic
// errors.
func wrappedBesideDynamic(base string) error {
	return errors.Join(fmt.Errorf("%w: owner moved", recordfault.ErrIdentityMismatch), validate(base)) // want "classify/compose recordfault.ErrIdentityMismatch composed beside dynamic validate(base) outside prooferr.Classify"
}

// nestedJoinBesideDynamic joins a nested join of classes beside a dynamic
// error.
func nestedJoinBesideDynamic(base string) error {
	return errors.Join(errors.Join(tdtask.ErrRequestConflict, os.ErrClosed), validate(base)) // want "classify/compose task.ErrRequestConflict composed beside dynamic validate(base) outside prooferr.Classify"
}

// starWidthWrap wraps err and the class: the * width consumes the first
// argument, so %w takes err and the second %w the class.
func starWidthWrap(base string) error {
	err := publishBridge(base)
	return fmt.Errorf("%*w %w", 1, err, tdtask.ErrRequestConflict) // want "classify/compose task.ErrRequestConflict composed beside dynamic err outside prooferr.Classify"
}

// variadicLiteral joins a class and a dynamic error spread from one literal.
func variadicLiteral(base string) error {
	err := publishBridge(base)
	return errors.Join([]error{tdtask.ErrEvidenceFault, err}...) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
}

// nestedVariadicLiteral wraps a dynamic error beside a spread literal
// holding the class.
func nestedVariadicLiteral(base string) error {
	err := publishBridge(base)
	return fmt.Errorf("%w: %w", err, errors.Join([]error{tdtask.ErrEvidenceFault}...)) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
}

func convertedDecision(err error) bool {
	return errors.Is(err, error(tdtask.ErrEvidenceFault)) // want "classify/decide errors.Is decides task.ErrEvidenceFault outside prooferr.DecisionIs"
}

func convertedComposition(err error) error {
	return errors.Join(error(fmt.Errorf("%w", tdtask.ErrEvidenceFault)), err) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
}

// An inner owner cannot account for a later, unclassified sibling.
func nestedOutcome(err error) error {
	return errors.Join(prooferr.JoinOutcome(tdtask.ErrEvidenceFault), err) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
}

func nestedObservation(err error) error {
	return fmt.Errorf("%w: %w", prooferr.RecordObservation(tdtask.ErrEvidenceFault), err) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
}

func nestedClassification(err error) error {
	return errors.Join(prooferr.Classify(tdtask.ErrEvidenceFault, nil), err) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
}

// The implicit element after the key belongs at index four, not one.
func sparseWrap(err error) error {
	const offset = 3
	args := []any{offset: os.ErrClosed, tdtask.ErrEvidenceFault, 0: err}
	return fmt.Errorf("%[5]w: %[1]w", args...) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
}

func reorderedWrap(err error) error {
	return fmt.Errorf("%[2]w: %[1]w", []any{2: os.ErrInvalid, 1: err, 0: tdtask.ErrEvidenceFault}...) // want "classify/compose task.ErrEvidenceFault composed beside dynamic err outside prooferr.Classify"
}

func reassignedRange(err error) bool {
	for _, candidate := range []error{os.ErrClosed} {
		candidate = tdtask.ErrEvidenceFault
		return errors.Is(err, candidate) // want "classify/decide errors.Is decides task.ErrEvidenceFault outside prooferr.DecisionIs"
	}
	return false
}

func repeatedRange(err error) bool {
	var candidate error
	for _, candidate = range []error{os.ErrClosed} {
		if candidate == err {
			return true
		}
	}
	for _, candidate = range []error{tdtask.ErrEvidenceFault} {
		return errors.Is(err, candidate) // want "classify/decide errors.Is decides task.ErrEvidenceFault outside prooferr.DecisionIs"
	}
	return false
}

var lastErr error

func packageFailure(err error) error {
	lastErr = err
	return errors.Join(tdtask.ErrEvidenceFault, lastErr) // want "classify/compose task.ErrEvidenceFault composed beside dynamic lastErr outside prooferr.Classify"
}

var currentErr = errors.New("initial")

func mutableSentinel(err error) error {
	currentErr = err
	return errors.Join(tdtask.ErrEvidenceFault, currentErr) // want "classify/compose task.ErrEvidenceFault composed beside dynamic currentErr outside prooferr.Classify"
}

var unknownErr = publishBridge("")

func unknownInitializer() error {
	return errors.Join(tdtask.ErrEvidenceFault, unknownErr) // want "classify/compose task.ErrEvidenceFault composed beside dynamic unknownErr outside prooferr.Classify"
}

func qualifiedRange(err error) bool {
	for _, candidate := range tdtask.ExportedVerdicts {
		return errors.Is(err, candidate) // want "classify/decide errors.Is decides task.ErrEvidenceFault outside prooferr.DecisionIs"
	}
	return false
}
