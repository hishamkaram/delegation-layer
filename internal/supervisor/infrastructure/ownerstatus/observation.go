// Package ownerstatus observes serving release and exact process closure separately.
package ownerstatus

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instanceprobe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprpc"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// OwnerStopState describes only the selected infrastructure serving role. It
// says nothing about Pueue, tasks, other generations or global root quiescence.
type OwnerStopState string

const (
	OwnerServingReleased OwnerStopState = "serving_released"
	OwnerNotInitialized  OwnerStopState = "not_initialized"
	OwnerStopBusy        OwnerStopState = "busy"
	OwnerStopUnknown     OwnerStopState = "unknown"
)

// OwnerProcessClosure is independent of serving release. A live retired owner
// may remain the sole daemon waiter after its listener and lease are released.
type OwnerProcessClosure string

const (
	OwnerProcessClosed  OwnerProcessClosure = "closed"
	OwnerProcessPending OwnerProcessClosure = "pending"
	OwnerProcessUnknown OwnerProcessClosure = "unknown"
)

type OwnerStopResult struct {
	State          OwnerStopState                `json:"state"`
	ProcessClosure OwnerProcessClosure           `json:"process_closure"`
	Startup        infrastartup.StartupReference `json:"startup,omitzero"`
	// Process identifies this startup's selected incarnation, not its liveness.
	Process infrastartup.ProcessIdentity `json:"process,omitzero"`
}

// WaitOwnerProcessClosed observes only the original incarnation, including after
// a successor is elected. It never sends another stop or substitutes that successor.
func WaitOwnerProcessClosed(ctx context.Context, reader *taskdir.ReadOnlyStore, expected infrastartup.StartupReference) (OwnerStopResult, error) {
	result := OwnerStopResult{State: OwnerStopUnknown, ProcessClosure: OwnerProcessUnknown, Startup: expected}
	selected, err := readOwnerClosureSelection(ctx, reader, expected)
	if err != nil {
		return result, err
	}
	return awaitOwnerClosure(ctx, reader, selected, result, true)
}

// ObserveOwnerProcessClosed reads the exact original incarnation once, even
// after a successor was accepted. Pending/unknown does not grant Start; callers
// which need to wait do so outside their bootstrap EX through the waiting API.
func ObserveOwnerProcessClosed(ctx context.Context, reader *taskdir.ReadOnlyStore, expected infrastartup.StartupReference) (OwnerStopResult, error) {
	result := OwnerStopResult{State: OwnerStopUnknown, ProcessClosure: OwnerProcessUnknown, Startup: expected}
	selected, err := readOwnerClosureSelection(ctx, reader, expected)
	if err != nil {
		return result, err
	}
	return ObserveSelected(ctx, reader, selected)
}

func readOwnerClosureSelection(ctx context.Context, reader *taskdir.ReadOnlyStore, expected infrastartup.StartupReference) (stoprecord.Locator, error) {
	if err := expected.Validate(); err != nil {
		return stoprecord.Locator{}, err
	}
	if err := ValidateContext(ctx, reader); err != nil {
		return stoprecord.Locator{}, err
	}
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		return stoprecord.Locator{}, err
	}
	selected, err := stoprecord.ReadSequence(ctx, reader, pin, expected.Sequence)
	if err != nil {
		return stoprecord.Locator{}, err
	}
	if selected.Reference != expected {
		return stoprecord.Locator{}, infraorigin.ErrIdentity
	}
	return selected, nil
}

// ValidateContext requires a finite observation budget and a borrowed reader.
func ValidateContext(ctx context.Context, reader *taskdir.ReadOnlyStore) error {
	if ctx == nil || reader == nil {
		return os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, finite := ctx.Deadline(); !finite {
		return os.ErrInvalid
	}
	return nil
}

// ObserveSelected checks the exact incarnation chosen before a stop or wait.
func ObserveSelected(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator) (OwnerStopResult, error) {
	result := OwnerStopResult{State: OwnerStopUnknown, ProcessClosure: OwnerProcessUnknown, Startup: selected.Reference}
	current, err := stoprpc.ReobserveSelected(ctx, reader, selected)
	if err != nil {
		return result, err
	}
	present, err := stoprpc.ProcessPresent(ctx, current)
	if err != nil {
		return result, err
	}
	result.Process = current.Assumption.Process
	if present {
		result.ProcessClosure = OwnerProcessPending
	}
	if current.ServingReleased || !present {
		successor, successorErr := stoprecord.SuccessorAccepted(ctx, reader, current)
		if successorErr != nil {
			return result, successorErr
		}
		if successor {
			return observeReleasedOwnerStop(ctx, reader, current, result)
		}
	}
	err = instanceprobe.Observe(ctx, filepath.Join(selected.Pin.Root(), instancefile.Name), func() error {
		var observeErr error
		result, observeErr = observeOwnerStopUnderLease(ctx, reader, current)
		return observeErr
	})
	return result, err
}

// The selected resident's immutable fence or exact process absence proves its
// serving release after another accepted birth holds the shared instance lease.
// A canonically settled, exactly absent owner may leave its original inert
// socket behind. A live released owner still requires endpoint absence.
func observeReleasedOwnerStop(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator, result OwnerStopResult) (OwnerStopResult, error) {
	socket, err := sockets.Observe(selected.Publication.Endpoint.Path)
	if err == nil {
		if result.ProcessClosure == OwnerProcessPending || !selected.ServingReleased && !selected.SettledAbsent {
			return result, infraorigin.ErrIdentity
		}
		if err = sockets.Match(socket, selected.Publication.Endpoint); err != nil {
			return result, err
		}
		if err = stoprpc.RequireInert(ctx, selected.Publication.Endpoint.Path); err != nil {
			return result, err
		}
	} else if !task.RecordAbsent(err) {
		return result, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	if _, err = stoprpc.ReobserveSelected(ctx, reader, selected); err != nil {
		return result, err
	}
	if err = sockets.RequireClosedOrMatching(ctx, reader, selected.Pin, selected.Publication.Endpoint); err != nil {
		return result, err
	}
	result.State = OwnerServingReleased
	if result.ProcessClosure != OwnerProcessPending {
		result.ProcessClosure = OwnerProcessClosed
	}
	return result, nil
}

func observeOwnerStopUnderLease(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator) (OwnerStopResult, error) {
	result := OwnerStopResult{State: OwnerStopUnknown, ProcessClosure: OwnerProcessUnknown, Startup: selected.Reference}
	current, err := stoprpc.ReobserveSelected(ctx, reader, selected)
	if err != nil {
		return result, err
	}
	present, err := stoprpc.ProcessPresent(ctx, current)
	if err != nil {
		return result, err
	}
	result.Process = current.Assumption.Process
	socket, socketErr := sockets.Observe(current.Publication.Endpoint.Path)
	if socketErr != nil && !task.RecordAbsent(socketErr) {
		return result, socketErr
	}
	if socketErr == nil {
		if err = sockets.Match(socket, current.Publication.Endpoint); err != nil {
			return result, err
		}
		if !present {
			if err = stoprpc.RequireInert(ctx, current.Publication.Endpoint.Path); err != nil {
				return result, err
			}
		}
	}
	if _, err = stoprpc.ReobserveSelected(ctx, reader, current); err != nil {
		return result, err
	}
	if !present {
		if err = sockets.RequireClosedOrMatching(ctx, reader, current.Pin, current.Publication.Endpoint); err != nil {
			return result, err
		}
		result.State, result.ProcessClosure = OwnerServingReleased, OwnerProcessClosed
	} else {
		result.ProcessClosure = OwnerProcessPending
		if current.ServingReleased && task.RecordAbsent(socketErr) {
			result.State = OwnerServingReleased
		}
	}
	return result, nil
}

// AwaitRelease waits for serving release, even if the original process remains live.
func AwaitRelease(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator, latest OwnerStopResult) (OwnerStopResult, error) {
	return awaitOwnerClosure(ctx, reader, selected, latest, false)
}

func awaitOwnerClosure(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator, latest OwnerStopResult, requireProcessClosed bool) (OwnerStopResult, error) {
	for {
		observed, err := ObserveSelected(ctx, reader, selected)
		if err != nil {
			return latest, err
		}
		latest = observed
		if latest.State == OwnerServingReleased && (!requireProcessClosed || latest.ProcessClosure == OwnerProcessClosed) {
			return latest, nil
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return latest, ctx.Err()
		case <-timer.C:
		}
	}
}
