package journalproof

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Failed is what a transaction releases when proving the records
// err may rest on failed: proofErr once, then each branch of err this
// transaction marked independent, whole and with its typed cause. Every
// other branch is a provisional verdict, value or authorization and is
// withheld; a join is never kept whole because one descendant is marked.
func Failed(proofErr, err error, marked func(error) bool) error {
	return errors.Join(append([]error{proofErr}, independentBranches(err, marked)...)...)
}

// independentBranches walks err's single and multiple unwraps and returns
// the branches this transaction marked, stopping at each mark.
func independentBranches(err error, marked func(error) bool) []error {
	if err == nil {
		return nil
	}
	if marked(err) {
		return []error{err}
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var branches []error
		for _, child := range joined.Unwrap() {
			branches = append(branches, independentBranches(child, marked)...)
		}
		return branches
	}
	return independentBranches(errors.Unwrap(err), marked)
}

// Provisional reports whether err may rest on what the transaction read:
// some branch is neither a fault this transaction marked independent nor
// absence. A provisional error is a refusal, so a pending listing it may rest
// on is counted before the final proof.
func Provisional(err error, marked func(error) bool) bool {
	if err == nil || marked(err) {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range joined.Unwrap() {
			if Provisional(child, marked) {
				return true
			}
		}
		return false
	}
	if cause := errors.Unwrap(err); cause != nil {
		return Provisional(cause, marked)
	}
	return !task.RecordAbsent(err)
}
