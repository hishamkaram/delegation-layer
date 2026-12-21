// Package controlentry binds replayed controls to their exact immutable operation and message.
package controlentry

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Record struct {
	Operation protocol.Operation `json:"operation"`
	Control   protocol.Control   `json:"control"`
}

func Save(ctx context.Context, records *taskdir.ControlDir, operation protocol.Operation, control protocol.Control) error {
	if operation != protocol.Cancel && operation != protocol.Reply && operation != protocol.Steer {
		return fmt.Errorf("%w: not a control operation", protocol.ErrProtocol)
	}
	if err := recordid.ValidateTaskID(control.ID); err != nil {
		return err
	}
	if control.Message != nil && control.Message.ID != control.ID {
		return protocol.ErrConflict
	}
	_, err := records.PutContext(ctx, "control-"+control.ID+".json", Record{Operation: operation, Control: control})
	// Only an established incompatible record is a conflict. An identical
	// replay whose proof failed is uncertainty, retried as the same control.
	if prooferr.DecisionIs(err, task.ErrEvidenceFault) {
		return prooferr.Classify(protocol.ErrConflict, err)
	}
	return err
}
