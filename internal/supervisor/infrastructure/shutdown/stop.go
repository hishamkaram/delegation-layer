// Package shutdown requests serving release from a single selected owner.
package shutdown

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprpc"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// StopOwnerServingAt refuses a changed current owner before contacting it.
// The selected locator remains the subject throughout the shared stop protocol.
func StopOwnerServingAt(ctx context.Context, reader *taskdir.ReadOnlyStore, expected infrastartup.StartupReference) (ownerstatus.OwnerStopResult, error) {
	result := ownerstatus.OwnerStopResult{State: ownerstatus.OwnerStopUnknown, ProcessClosure: ownerstatus.OwnerProcessUnknown}
	if err := expected.Validate(); err != nil {
		return result, err
	}
	if err := ownerstatus.ValidateContext(ctx, reader); err != nil {
		return result, err
	}
	selected, found, err := stoprecord.ReadLatest(ctx, reader)
	if err != nil {
		return result, err
	}
	if !found || selected.Reference != expected {
		return result, task.ErrLockBusy
	}
	return stopSelectedOwnerServing(ctx, reader, selected)
}

// StopOwnerServing contacts one existing selected owner at most once. It never
// initializes, elects, repairs, starts or replays work. The caller owns its
// finite context and borrowed reader. A released serving role is not process
// closure: the same incarnation can remain the only waiter for a live daemon.
func StopOwnerServing(ctx context.Context, reader *taskdir.ReadOnlyStore) (ownerstatus.OwnerStopResult, error) {
	result := ownerstatus.OwnerStopResult{State: ownerstatus.OwnerStopUnknown, ProcessClosure: ownerstatus.OwnerProcessUnknown}
	if err := ownerstatus.ValidateContext(ctx, reader); err != nil {
		return result, err
	}
	selected, found, err := stoprecord.ReadLatest(ctx, reader)
	if err != nil {
		return result, err
	}
	if !found {
		if err = requireNoOwnerStopResidue(ctx, reader); err != nil {
			return result, err
		}
		result.State = ownerstatus.OwnerNotInitialized
		return result, nil
	}
	return stopSelectedOwnerServing(ctx, reader, selected)
}

func stopSelectedOwnerServing(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator) (ownerstatus.OwnerStopResult, error) {
	result := ownerstatus.OwnerStopResult{State: ownerstatus.OwnerStopUnknown, ProcessClosure: ownerstatus.OwnerProcessUnknown}
	result.Startup = selected.Reference
	if err := peerauth.RequireBoot(ctx, selected.BootID); err != nil {
		return result, err
	}
	result, err := ownerstatus.ObserveSelected(ctx, reader, selected)
	if err != nil || result.State == ownerstatus.OwnerServingReleased {
		return result, err
	}
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return result, err
	}
	deadline, _ := ctx.Deadline() // The public boundary requires a finite caller.
	request := ownerframe.OwnerStopRequest{StopProtocol: ownerwire.StopProtocol, RootID: selected.Pin.RootID(), Owner: selected.Reference, PublicationSHA256: selected.PublicationSHA256, Client: infrastartup.ProcessIdentity{PID: self.PID(), StartToken: self.StartToken()}, Deadline: deadline.UTC().Format(time.RFC3339Nano)}
	reply, contactErr := stoprpc.Contact(ctx, reader, selected, request)
	if reply != (ownerframe.OwnerStopReply{}) {
		switch reply.Code {
		case ownerframe.OwnerStopBusy:
			result.State = ownerstatus.OwnerStopBusy
			return result, contactErr
		case ownerframe.OwnerStopFault:
			return result, errors.Join(infraprotocol.ErrOwnerRequest, contactErr)
		case ownerframe.OwnerStopAccepted:
			observed, observeErr := ownerstatus.AwaitRelease(ctx, reader, selected, result)
			return observed, errors.Join(contactErr, observeErr)
		}
	}
	observed, observeErr := ownerstatus.ObserveSelected(ctx, reader, selected)
	return observed, errors.Join(contactErr, observeErr)
}

// Every supported owner birth creates the persistent instance lease before
// accepting its intent. Only absence of both proves no owner was initialized;
// it grants no cleanup/election authority or process-closure evidence.
func requireNoOwnerStopResidue(ctx context.Context, reader *taskdir.ReadOnlyStore) (resultErr error) {
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, rootidentity.RequirePin(ctx, reader, pin)) }()
	residue := fmt.Errorf("%w: infrastructure owner lease or startup residue requires inspection", infraorigin.ErrIdentity)
	// A legitimate birth must create the instance inode before accepting its
	// intent. Recheck the journal and then require positive inode absence.
	if _, found, readErr := stoprecord.ReadLatest(ctx, reader); readErr != nil {
		return readErr
	} else if found {
		return residue
	}
	if _, err = os.Lstat(filepath.Join(pin.Root(), instancefile.Name)); err == nil {
		return residue
	} else if !task.RecordAbsent(err) {
		return err
	}
	return ctx.Err()
}
