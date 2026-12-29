// Package controlentry binds replayed controls to their exact immutable operation and message.
package controlentry

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Record struct {
	Operation protocol.Operation `json:"operation"`
	Control   protocol.Control   `json:"control"`
}

// Save returns the control to send. A control saved by the previous release has
// no author; a repeat that only names its surface is that same control.
func Save(ctx context.Context, records *taskdir.ControlDir, operation protocol.Operation, control protocol.Control) (protocol.Control, error) {
	if operation != protocol.Cancel && operation != protocol.Reply && operation != protocol.Steer {
		return control, fmt.Errorf("%w: not a control operation", protocol.ErrProtocol)
	}
	if err := recordid.ValidateTaskID(control.ID); err != nil {
		return control, err
	}
	if control.Message != nil && control.Message.ID != control.ID {
		return control, protocol.ErrConflict
	}
	name := "control-" + control.ID + ".json"
	_, err := records.PutContext(ctx, name, Record{Operation: operation, Control: control})
	if prooferr.DecisionIs(err, task.ErrEvidenceFault) && control.Message != nil && author.IsSurface(control.Message.Author) {
		unlabelled := control.WithoutAuthor()
		_, savedErr := records.PutContext(ctx, name, Record{Operation: operation, Control: unlabelled})
		if savedErr == nil {
			return unlabelled, nil
		}
		if !prooferr.DecisionIs(savedErr, task.ErrEvidenceFault) {
			return control, savedErr
		}
	}
	// Only an established incompatible record is a conflict. An identical
	// replay whose proof failed is uncertainty, retried as the same control.
	if prooferr.DecisionIs(err, task.ErrEvidenceFault) {
		return control, prooferr.Classify(protocol.ErrConflict, err)
	}
	return control, err
}
