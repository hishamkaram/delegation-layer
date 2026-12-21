package eligibility

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/capturerecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/remoteuse"
)

var ErrRetirementBlocked = errors.New("remote data retirement is blocked")

func Blockers(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, role remotedata.Role, layout taskremote.RemoteDataLayout, checkExecution bool) ([]string, error) {
	if record, retired, err := tombstone.ReadRetirement(ctx, reader, id, role); err != nil {
		return nil, err
	} else if retired {
		if record.StorageLayout != layout {
			return nil, taskfault.ErrIdentityMismatch
		}
		return []string{}, nil
	}
	blockers := []string{}
	if role == remotedata.Origin {
		facts, err := remote.ReadOriginAdmission(ctx, reader, id)
		if err != nil {
			return nil, err
		}
		if !facts.Sent && !facts.Rejected {
			blockers = append(blockers, "origin_not_sent")
		}
	} else {
		taskBlockers, err := destinationBlockers(ctx, reader, id, layout, checkExecution)
		if err != nil {
			return nil, err
		}
		blockers = append(blockers, taskBlockers...)
	}
	consumers, err := consumerBlockers(ctx, reader, id, role, checkExecution)
	return append(blockers, consumers...), err
}

func destinationBlockers(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, layout taskremote.RemoteDataLayout, checkExecution bool) ([]string, error) {
	request, err := reader.ReadTaskRequest(ctx, id)
	if err != nil {
		return nil, err
	}
	if request.Remote == nil {
		return nil, taskfault.ErrIdentityMismatch
	}
	blockers := []string{}
	if layout == taskremote.RemoteDataLegacy && request.Remote.InputSHA256 != "" {
		blockers = append(blockers, "legacy_inputs_consumers_unknown")
	}
	closed, err := remoteTaskClosed(ctx, reader, id, checkExecution)
	if err != nil {
		return nil, err
	}
	if !closed {
		blockers = append(blockers, "task_not_closed")
	}
	if closed && checkExecution {
		released, releaseErr := reader.RemoteExecutionReleased(ctx, id)
		if releaseErr != nil {
			return nil, releaseErr
		}
		if !released {
			blockers = append(blockers, "execution_owned")
		}
	}
	if len(request.Remote.OutputPaths) > 0 {
		// A blocked apply deletes nothing, so it proves nothing.
		if err = hasCompleteCapture(ctx, reader, id, checkExecution && len(blockers) == 0); task.RecordAbsent(err) {
			blockers = append(blockers, "capture_pending")
		} else if err != nil {
			return nil, err
		}
	}
	return blockers, nil
}

// remoteTaskClosed reads a task's closure for a preview, and proves it for
// the apply that deletes bytes on it. checkExecution marks the apply.
func remoteTaskClosed(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, checkExecution bool) (bool, error) {
	if checkExecution {
		return reader.ProveRemoteTaskClosed(ctx, id)
	}
	return reader.RemoteTaskClosed(ctx, id)
}

// hasCompleteCapture reads a task's capture receipt for a preview. With prove
// it also makes that receipt durable, for the apply that deletes bytes on it:
// one barrier of the capture journal after its records were read.
func hasCompleteCapture(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, prove bool) error {
	root, err := os.OpenRoot(reader.Root())
	if err != nil {
		return err
	}
	_, err = capturerecord.ReadCapturePassive(ctx, root, reader.RootID(), id)
	if err = errors.Join(err, root.Close()); err != nil || !prove {
		return err
	}
	return reader.ProveRemoteCapture(ctx, id)
}

func consumerBlockers(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, role remotedata.Role, checkExecution bool) ([]string, error) {
	names, err := reader.RemoteRecordNames(ctx, id, role == remotedata.Origin)
	if task.RecordAbsent(err) && role == remotedata.Destination {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	blockers := []string{}
	for _, name := range names {
		if !strings.HasPrefix(name, "use-") {
			continue
		}
		blocker, e := consumerBlocker(ctx, reader, id, role, name, checkExecution)
		if e != nil {
			if blocker != "" {
				blockers = append(blockers, blocker)
			}
			return blockers, e
		}
		if blocker != "" {
			blockers = append(blockers, blocker)
		}
	}
	return blockers, nil
}

func consumerBlocker(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, role remotedata.Role, name string, checkExecution bool) (string, error) {
	var use remoteuse.Record
	if err := reader.ReadRemoteRecord(ctx, id, role == remotedata.Origin, false, name, &use); err != nil {
		return "", err
	}
	expected, err := remoteuse.Name(use)
	if err != nil || expected != name {
		return "", prooferr.Classify(task.ErrEvidenceFault, err)
	}
	consumer, err := reader.RemoteReader(ctx, use.Root)
	if err != nil {
		return "consumer_unavailable:" + use.TaskID, errors.Join(ErrRetirementBlocked, err)
	}
	err = inspectConsumer(ctx, consumer, use, checkExecution)
	err = errors.Join(err, consumer.Close())
	if prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, ErrRetirementBlocked) }) {
		return "consumer_not_closed:" + use.TaskID, nil
	}
	return "", err
}

func inspectConsumer(ctx context.Context, reader *taskdir.ReadOnlyStore, use remoteuse.Record, checkExecution bool) error {
	if reader.RootID() != use.RootID {
		return taskfault.ErrIdentityMismatch
	}
	request, err := reader.ReadTaskRequest(ctx, use.TaskID)
	if task.RecordAbsent(err) {
		return ErrRetirementBlocked
	}
	if err != nil {
		return err
	}
	if request.CanonicalCwd != use.Cwd {
		return taskfault.ErrIdentityMismatch
	}
	closed, err := remoteTaskClosed(ctx, reader, use.TaskID, checkExecution)
	if err != nil {
		return err
	}
	if !closed {
		return ErrRetirementBlocked
	}
	if checkExecution {
		released, releaseErr := reader.RemoteExecutionReleased(ctx, use.TaskID)
		if releaseErr != nil {
			return releaseErr
		}
		if !released {
			return ErrRetirementBlocked
		}
	}
	if request.Remote != nil && len(request.Remote.OutputPaths) > 0 {
		if err = hasCompleteCapture(ctx, reader, use.TaskID, checkExecution); task.RecordAbsent(err) {
			return ErrRetirementBlocked
		}
		return err
	}
	return nil
}
