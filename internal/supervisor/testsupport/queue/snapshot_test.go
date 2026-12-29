package queue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// This is scripted completed status-command error DATA, grounded in the
// natural-exit/empty-stream shape of the failed CI observation. It establishes
// no native process lifetime, daemon Wait custody or completion authority.
type completedSnapshotExitError int

func (completedSnapshotExitError) Error() string   { return "fixture completed status command" }
func (e completedSnapshotExitError) ExitCode() int { return int(e) }
func (e completedSnapshotExitError) Exited() bool  { return e > 0 }

func completedSnapshotTransient() error {
	return errors.Join(queueprotocol.ErrUnknown, commandstatus.ErrStatusOperational,
		completedSnapshotExitError(1), queueprotocol.ErrUnknown, io.EOF, commandstatus.ErrStatusTransient)
}

func snapshotWaitContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	t.Cleanup(cancel)
	return ctx
}

func TestWaitForEmptySnapshotObservesReadinessAfterCompletedTransient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		calls, settled := 0, 0
		snapshot, err := WaitForEmptySnapshot(ctx, func(context.Context) (queuestatus.QueueSnapshot, error, error) {
			if calls != settled {
				t.Fatal("new observation overlapped the previous attempt's cleanup")
			}
			calls++
			settled++ // This callback returns only after its attempt owner settles.
			if calls == 1 {
				return queuestatus.QueueSnapshot{}, completedSnapshotTransient(), nil
			}
			return queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{}}, nil, nil
		})
		if err != nil || len(snapshot.Jobs) != 0 || calls != 2 || settled != 2 {
			t.Fatalf("born supervisor never reached its complete empty observation: jobs=%d calls=%d settled=%d err=%v", len(snapshot.Jobs), calls, settled, err)
		}
	})
}

func TestWaitForEmptySnapshotDoesNotHideFaultBehindLaterSuccess(t *testing.T) {
	for _, fault := range []error{os.ErrPermission, queueprotocol.ErrBinding, queueprotocol.ErrControlLimit, io.ErrUnexpectedEOF, queueprotocol.ErrInFlight, errors.New("capture failed"), fmt.Errorf("%w: malformed status schema", queueprotocol.ErrUnknown)} {
		t.Run(fault.Error(), func(t *testing.T) {
			calls := 0
			_, err := WaitForEmptySnapshot(snapshotWaitContext(t), func(context.Context) (queuestatus.QueueSnapshot, error, error) {
				calls++
				if calls == 1 {
					return queuestatus.QueueSnapshot{}, errors.Join(completedSnapshotTransient(), fault), nil
				}
				return queuestatus.QueueSnapshot{}, nil, nil
			})
			if !errors.Is(err, fault) || calls != 1 {
				t.Fatalf("fault was hidden by a later successful observation: calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestWaitForEmptySnapshotIndependentCleanupAlwaysStopsObservation(t *testing.T) {
	calls := 0
	_, err := WaitForEmptySnapshot(snapshotWaitContext(t), func(context.Context) (queuestatus.QueueSnapshot, error, error) {
		calls++
		if calls == 1 {
			// EOF is allowed in the completed status tree, but never when it is
			// a distinct cleanup failure. The separate boundary retains that fact.
			return queuestatus.QueueSnapshot{}, completedSnapshotTransient(), io.EOF
		}
		return queuestatus.QueueSnapshot{}, nil, nil
	})
	if !errors.Is(err, io.EOF) || calls != 1 {
		t.Fatalf("cleanup failure allowed another snapshot: calls=%d err=%v", calls, err)
	}
}

type snapshotRetainedCleanupError struct{ cause error }

func (*snapshotRetainedCleanupError) Error() string           { return "fixture retained cleanup" }
func (e *snapshotRetainedCleanupError) Unwrap() error         { return e.cause }
func (*snapshotRetainedCleanupError) RetainsResidentCleanup() {}

func TestWaitForEmptySnapshotCannotTreatRetainedOrUncompletedErrorAsStatus(t *testing.T) {
	for _, failure := range []error{
		&snapshotRetainedCleanupError{cause: completedSnapshotTransient()},
		errors.Join(queueprotocol.ErrUnknown, commandstatus.ErrStatusOperational, commandstatus.ErrStatusTransient),
		errors.Join(completedSnapshotTransient(), completedSnapshotExitError(2)),
		errors.Join(queueprotocol.ErrUnknown, commandstatus.ErrStatusOperational, commandstatus.ErrStatusTransient, completedSnapshotExitError(-1)),
	} {
		t.Run(failure.Error(), func(t *testing.T) {
			calls := 0
			_, err := WaitForEmptySnapshot(snapshotWaitContext(t), func(context.Context) (queuestatus.QueueSnapshot, error, error) {
				calls++
				if calls == 1 {
					return queuestatus.QueueSnapshot{}, failure, nil
				}
				return queuestatus.QueueSnapshot{}, nil, nil
			})
			if !errors.Is(err, failure) || calls != 1 {
				t.Fatalf("unsettled/retained command was replaced by a later snapshot: calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestWaitForEmptySnapshotRefusesNonemptyQueueImmediately(t *testing.T) {
	calls := 0
	snapshot, err := WaitForEmptySnapshot(snapshotWaitContext(t), func(context.Context) (queuestatus.QueueSnapshot, error, error) {
		calls++
		if calls == 1 {
			return queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{{ID: 7}}}, nil, nil
		}
		return queuestatus.QueueSnapshot{}, nil, nil
	})
	if err == nil || len(snapshot.Jobs) != 1 || calls != 1 {
		t.Fatalf("unexpected queue activity disappeared behind a later empty snapshot: jobs=%d calls=%d err=%v", len(snapshot.Jobs), calls, err)
	}
}

func TestWaitForEmptySnapshotGuardChangesCannotReachLaterSuccess(t *testing.T) {
	for _, reason := range []string{"daemon absent", "daemon identity changed", "root identity changed", "original restart changed", "successor changed", "pending fence lost"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				fault, calls := errors.New(reason), 0
				_, err := WaitForEmptySnapshot(ctx, func(context.Context) (queuestatus.QueueSnapshot, error, error) {
					calls++
					switch calls {
					case 1:
						return queuestatus.QueueSnapshot{}, completedSnapshotTransient(), nil
					case 2:
						return queuestatus.QueueSnapshot{}, fault, nil
					default:
						return queuestatus.QueueSnapshot{}, nil, nil
					}
				})
				if !errors.Is(err, fault) || calls != 2 {
					t.Fatalf("changed resource/fence was hidden: calls=%d err=%v", calls, err)
				}
			})
		})
	}
}

func TestWaitForEmptySnapshotExpiryPreservesLastObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		last, calls := completedSnapshotTransient(), 0
		_, err := WaitForEmptySnapshot(ctx, func(context.Context) (queuestatus.QueueSnapshot, error, error) {
			calls++
			return queuestatus.QueueSnapshot{}, last, nil
		})
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, last) || calls != 1 {
			t.Fatalf("observation outlived its caller or lost its cause: calls=%d err=%v", calls, err)
		}
	})
}
