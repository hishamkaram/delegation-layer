package canonicalrecord

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Comparison is one bounded read of a saved record compared with a
// caller's canonical bytes. Read reports that content was read, matching or
// not, oversized included: a positive read the next proof must cover.
// Verdict is the disagreement decided from that content. Fault is I/O
// independent of any verdict: the open or read failure that left no content,
// or a close failure after content was read. Absence is a fault and no read.
type Comparison struct {
	Read    bool
	Verdict error
	Fault   error
}

// UnreadFault is the evidence fault of a record whose content could not be
// read. It keeps its cause, so absence stays absence.
func (c Comparison) UnreadFault() error {
	return prooferr.Classify(task.ErrEvidenceFault, c.Fault)
}

func Compare(name string, saved, data []byte, readErr, closeErr error) Comparison {
	if closeErr != nil {
		closeErr = fmt.Errorf("closing control record %s: %w", name, closeErr)
	}
	switch {
	case errors.Is(readErr, controlrecord.ErrControlRecordTooBig):
		return Comparison{Read: true, Verdict: prooferr.Classify(fmt.Errorf("%w: control record %s", task.ErrEvidenceFault, name), readErr), Fault: closeErr}
	case readErr != nil:
		return Comparison{Fault: errors.Join(readErr, closeErr)}
	case !bytes.Equal(saved, data):
		return Comparison{Read: true, Verdict: fmt.Errorf("%w: control record %s is not the canonical value", task.ErrEvidenceFault, name), Fault: closeErr}
	}
	return Comparison{Read: true, Fault: closeErr}
}
