package schedulerhost

import (
	"context"
	"errors"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/installation/login"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

type Snapshot hostclient.Snapshot

func recoverySessionLost(ctx context.Context, root string) (bool, error) {
	if !login.SessionLost(ctx) && !errors.Is(context.Cause(ctx), interrupt.ErrTerminated) {
		return false, nil
	}
	// Session loss can precede the first pause request. Classifying an
	// exit never grants a launch. HandoffOperation still gates re-entry.
	state, err := activation.Read()
	if err != nil {
		return false, err
	}
	change := state.ForRoot(root)
	return change != nil && change.Phase != activation.Offered, nil
}

func HandoffOperation(root string) (string, error) {
	state, err := activation.Read()
	if err != nil {
		return "", err
	}
	change := state.ForRoot(root)
	if change.Restarting() {
		return change.Operation, nil
	}
	return "", nil
}

func (s Snapshot) LoginArgs(root, operation string) []string {
	if !s.Active {
		return nil
	}
	args := []string{"--root", root, "scheduler", "serve", "--scheduler-handoff=" + operation}
	if s.RetentionOlderThan != "" {
		args = append(args, "--retention-older-than", s.RetentionOlderThan)
	}
	if s.PueueConfig != "" {
		args = append(args, "--pueue-config", s.PueueConfig)
	}
	return args
}

func InspectUpgrade(ctx context.Context, root string, predicates predicate.Registry) (Snapshot, error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, predicates)
	if pathstate.OnlyMissing(err) {
		return Snapshot{}, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	snapshot, err := (hostclient.Query{Store: reader}).InspectUpgrade(ctx)
	return Snapshot(snapshot), errors.Join(err, reader.Close())
}

func PauseUpgrade(ctx context.Context, root string, snapshot Snapshot, predicates predicate.Registry) error {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, predicates)
	if !snapshot.Active && pathstate.OnlyMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	query := hostclient.Query{Store: reader}
	lost, err := query.Lost(ctx, hostclient.Snapshot(snapshot))
	if err == nil {
		if lost {
			err = confirmIdle(ctx, root, predicates, query, snapshot)
		} else {
			err = query.PauseUpgrade(ctx, hostclient.Snapshot(snapshot))
		}
	}
	return errors.Join(err, reader.Close())
}

func confirmIdle(ctx context.Context, root string, predicates predicate.Registry, query hostclient.Query, snapshot Snapshot) (result error) {
	store, err := taskdir.OpenStoreWithPredicatesContext(ctx, root, predicates)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, store.Close()) }()
	if store.RootID != query.Store.RootID() {
		return protocol.ErrIdentity
	}
	owner, err := host.AcquireHostLease(ctx, store)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, owner.Close()) }()
	execution, err := scheduler.AcquireOwnerLease(ctx, store)
	if err != nil {
		return err
	}
	lost, err := query.Lost(ctx, hostclient.Snapshot(snapshot))
	if !lost {
		err = errors.Join(protocol.ErrIdentity, err)
	}
	return errors.Join(err, execution.Close())
}

func ResumeUpgrade(ctx context.Context, root string, snapshot Snapshot, executable, operation string, predicates predicate.Registry) (Snapshot, error) {
	if !snapshot.Active {
		return snapshot, nil
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, predicates)
	if err != nil {
		return snapshot, err
	}
	resumed, err := (hostclient.Query{Store: reader, Operation: operation}).ResumeUpgrade(ctx, hostclient.Snapshot(snapshot), executable)
	return Snapshot(resumed), errors.Join(err, reader.Close())
}

func ShouldResume(ctx context.Context, root string, snapshot Snapshot, operation string, predicates predicate.Registry) (bool, error) {
	if !snapshot.Active {
		return false, nil
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, predicates)
	if err != nil {
		return false, err
	}
	needed, err := (hostclient.Query{Store: reader, Operation: operation}).ShouldResume(ctx, hostclient.Snapshot(snapshot))
	return needed, errors.Join(err, reader.Close())
}

func restartHost(ctx context.Context, root, self string, snapshot Snapshot, env []string) error {
	selected, err := activation.Selected(root)
	if err != nil {
		return err
	}
	if selected == "" {
		selected = self
	}
	executable, err := verifiedexec.LocatePath(selected)
	if err != nil {
		return err
	}
	operation, err := HandoffOperation(root)
	if err != nil || operation == "" {
		return errors.Join(activation.ErrConflict, err)
	}
	args, err := login.Reentry(ctx, snapshot.LoginArgs(root, operation))
	if err != nil {
		return err
	}
	return syscall.Exec(executable, append([]string{executable}, args...), env)
}

func AwaitReady(ctx context.Context, root string, snapshot Snapshot, executable, operation string, predicates predicate.Registry) (Snapshot, error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, predicates)
	if err != nil {
		return snapshot, err
	}
	resumed, err := (hostclient.Query{Store: reader, Operation: operation}).AwaitReady(ctx, hostclient.Snapshot(snapshot), executable, true)
	return Snapshot(resumed), errors.Join(err, reader.Close())
}
