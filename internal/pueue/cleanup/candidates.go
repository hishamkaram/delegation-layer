// Package cleanup tracks which rows a private maintenance pass must exclude.
// The supervisor decides eligibility. Only the controller can remove a row.
package cleanup

import (
	"errors"
	"fmt"

	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Candidates carries one pass's exclusions across sequential queue captures.
// It is owned by the controller. Its zero value starts a fresh pass.
type Candidates struct {
	candidates []queuestatus.Job
	failed     map[int64]struct{}
	faults     error
}

// Recapture carries the pass's accumulated failures, but no stale queue rows.
// The previous capture is retired. The successor alone updates the shared set.
func (capture Candidates) Recapture() Candidates {
	return Candidates{failed: capture.failed, faults: capture.faults}
}

// Select retains only rows whose proof has not failed in this pass.
func (capture *Candidates) Select(jobs []queuestatus.Job) {
	capture.candidates = capture.withoutFailed(jobs)
}

// Jobs borrows the surviving candidates for the current step.
func (capture Candidates) Jobs() []queuestatus.Job { return capture.candidates }

// Faults returns the original candidate failures in encounter order.
func (capture Candidates) Faults() error { return capture.faults }

// UnprovenCandidate reports a candidate whose evidence could not be proven
// durable to the maintenance pass, which excludes it until a later pass proves
// it. Any other failure is not such a fault.
func UnprovenCandidate(job queuestatus.Job, err error) error {
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		return nil
	}
	return &CandidateError{JobID: job.ID, Err: err}
}

// CandidateError reports one captured candidate whose application
// evidence could not be proven durable. Its cause is always
// prooferr.ErrUncertainDurability. A preparer or authorizer error whose every
// cause, through joins, is one of these is partial: the pass excludes those candidates from every later
// effect, keeps going for the others and reports the faults when it ends.
type CandidateError struct {
	JobID int64
	Err   error
}

func (f *CandidateError) Error() string {
	return fmt.Sprintf("private cleanup candidate %d: %v", f.JobID, f.Err)
}

func (f *CandidateError) Unwrap() error { return f.Err }

// RecordFaults adds err to the capture when it is made only of
// candidate faults and reports whether it was. Any other cause fails the step
// whole.
func (capture *Candidates) RecordFaults(err error) bool {
	var ids []int64
	if !candidateFaultIDs(err, &ids) {
		return false
	}
	if capture.failed == nil {
		capture.failed = make(map[int64]struct{}, len(ids))
	}
	for _, id := range ids {
		capture.failed[id] = struct{}{}
	}
	capture.faults = errors.Join(capture.faults, err)
	capture.candidates = capture.withoutFailed(capture.candidates)
	return true
}

// candidateFaultIDs appends the job of each candidate fault in err and reports
// whether err, through any joins, is made only of candidate faults.
func candidateFaultIDs(err error, ids *[]int64) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		for _, cause := range causes {
			if !candidateFaultIDs(cause, ids) {
				return false
			}
		}
		return len(causes) != 0
	}
	// Only the candidate error itself counts: a wrapper could also carry
	// another cause, so it fails the step whole.
	var fault, wrapped *CandidateError
	if !errors.As(err, &fault) || errors.As(errors.Unwrap(err), &wrapped) || !errors.Is(fault.Err, prooferr.ErrUncertainDurability) {
		return false
	}
	*ids = append(*ids, fault.JobID)
	return true
}

func (capture Candidates) withoutFailed(jobs []queuestatus.Job) []queuestatus.Job {
	kept := make([]queuestatus.Job, 0, len(jobs))
	for _, job := range jobs {
		if _, failed := capture.failed[job.ID]; !failed {
			kept = append(kept, job)
		}
	}
	return kept
}

// RemovableIDs excludes failed candidates even if the plan names them.
func (capture Candidates) RemovableIDs(ids []int64) []int64 {
	kept := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, failed := capture.failed[id]; !failed {
			kept = append(kept, id)
		}
	}
	return kept
}

// WithholdFaults records each candidate fault joined into err and
// returns the other causes. Unlike a preparer or authorizer error, a custody
// error never withholds the rest of the capture, so its candidate faults are
// separated from its other causes.
func (capture *Candidates) WithholdFaults(err error) error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var rest []error
		for _, cause := range joined.Unwrap() {
			if other := capture.WithholdFaults(cause); other != nil {
				rest = append(rest, other)
			}
		}
		return errors.Join(rest...)
	}
	if err == nil || capture.RecordFaults(err) {
		return nil
	}
	return err
}
