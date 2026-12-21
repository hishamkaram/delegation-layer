package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/endpointpeer"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/endpointprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// ErrExecutionTargetUnverified marks every observation that could not prove
// which process would run newly admitted work. It is advisory: the caller
// decides how an unknown target affects its own policy.
var ErrExecutionTargetUnverified = errors.New("supervisor execution target is unverified")

// ExecutionTargetState is the read-only fact observed for the supervisor
// process that would run newly admitted work. The zero value is no fact.
type ExecutionTargetState uint8

const (
	// ExecutionTargetUnknown is no verified fact.
	ExecutionTargetUnknown ExecutionTargetState = iota
	// ExecutionTargetAbsent means no private daemon was recorded or reachable
	// at observation: the root has no private supervisor directory, or its
	// complete generation has neither a PID record nor an endpoint socket.
	// Admission would start the daemon from the calling process.
	ExecutionTargetAbsent
	// ExecutionTargetRunning is a daemon whose recorded PID, native start
	// token, and connected endpoint peer credentials agree.
	ExecutionTargetRunning
)

// ExecutionTarget is one immutable observation of the private supervisor
// process. Only this package creates verified values.
type ExecutionTarget struct {
	state      ExecutionTargetState
	pid        int
	startToken string
}

// State returns the observed fact.
func (t ExecutionTarget) State() ExecutionTargetState { return t.state }

// PID returns the verified daemon PID, or zero when the target is not running.
func (t ExecutionTarget) PID() int { return t.pid }

// StartToken returns the native process start token bound to PID, or empty
// when the target is not running.
func (t ExecutionTarget) StartToken() string { return t.startToken }

// ObservePrivateExecutionTarget reports the private supervisor process for a
// Delegate state root without locks, writes, subprocesses, signals, repair, or
// start. Every failure, unsupported platform, transition, or identity race is
// returned as an error wrapping ErrExecutionTargetUnverified with an unknown
// target.
func ObservePrivateExecutionTarget(ctx context.Context, stateRoot string, options Options) (ExecutionTarget, error) {
	target, err := observePrivateExecutionTarget(ctx, stateRoot, options)
	if err != nil {
		return ExecutionTarget{}, errors.Join(ErrExecutionTargetUnverified, err)
	}
	return target, nil
}

func observePrivateExecutionTarget(ctx context.Context, stateRoot string, options Options) (target ExecutionTarget, resultErr error) {
	if ctx == nil {
		return ExecutionTarget{}, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return ExecutionTarget{}, err
	}
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return ExecutionTarget{}, protocol.ErrConfiguration
	}
	_, err := os.Lstat(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return ExecutionTarget{state: ExecutionTargetAbsent}, nil
	}
	if err != nil {
		return ExecutionTarget{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("inspect private supervisor directory: %w", err))
	}
	published, err := completePrivateExecutionGeneration(stateRoot)
	if err != nil {
		return ExecutionTarget{}, err
	}
	observer, err := NewClient(published, options)
	if err != nil {
		return ExecutionTarget{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, observer.Close()) }()
	target, err = observer.observeExecutionTarget(ctx)
	if err != nil {
		return ExecutionTarget{}, err
	}
	current, err := completePrivateExecutionGeneration(stateRoot)
	if err != nil {
		return ExecutionTarget{}, err
	}
	if current != published {
		return ExecutionTarget{}, fmt.Errorf("%w: private supervisor generation changed during observation", protocol.ErrBinding)
	}
	return target, nil
}

// completePrivateExecutionGeneration returns the published binding only when
// the canonical generation decision is complete: no bootstrap, publication,
// migration, or recovery alias is pending.
func completePrivateExecutionGeneration(stateRoot string) (supervisorref.SupervisorRef, error) {
	facts, err := generationfacts.Load(stateRoot)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if facts.PublishedErr != nil {
		return supervisorref.SupervisorRef{}, facts.PublishedErr
	}
	if !facts.PublishedFound {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: private supervisor generation is not published", protocol.ErrBinding)
	}
	phase, err := facts.Phase(facts.Published)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	if phase != generationphase.Complete {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: private supervisor generation transition is pending", protocol.ErrBinding)
	}
	return facts.Published, nil
}

func (c *Client) observeExecutionTarget(ctx context.Context) (ExecutionTarget, error) {
	authenticated, err := c.runtimeConfigAuthenticated()
	if err != nil {
		return ExecutionTarget{}, err
	}
	if !authenticated {
		return ExecutionTarget{}, fmt.Errorf("%w: private supervisor config changed after publication", protocol.ErrBinding)
	}
	path, err := endpointprobe.SocketPath(c.runtimeBinding.Endpoint)
	if err != nil {
		return ExecutionTarget{}, err
	}
	if err = privatepath.RejectSymlinks(path); err != nil {
		return ExecutionTarget{}, err
	}
	pid, recorded, err := c.privateDaemonPID()
	if err != nil {
		return ExecutionTarget{}, err
	}
	if !recorded {
		return stoppedPrivateExecutionTarget(path)
	}
	before, _, err := c.inspectProcessIdentity(pid)
	if err != nil {
		return ExecutionTarget{}, err
	}
	peerContext, cancel := context.WithTimeout(ctx, c.options.ObservationTimeout)
	peer, err := endpointpeer.Observe(peerContext, path)
	cancel()
	if err != nil {
		return ExecutionTarget{}, err
	}
	after, _, err := c.inspectProcessIdentity(pid)
	if err != nil {
		return ExecutionTarget{}, err
	}
	pidAfter, recordedAfter, err := c.privateDaemonPID()
	if err != nil {
		return ExecutionTarget{}, err
	}
	if !recordedAfter || pidAfter != pid {
		return ExecutionTarget{}, fmt.Errorf("%w: private supervisor PID record changed during observation", protocol.ErrBinding)
	}
	if err = endpointpeer.Verify(before, after, peer, os.Geteuid()); err != nil {
		return ExecutionTarget{}, err
	}
	return ExecutionTarget{state: ExecutionTargetRunning, pid: pid, startToken: before.StartToken}, nil
}

// stoppedPrivateExecutionTarget classifies a complete generation without a
// PID record. Only a missing endpoint is absence; an existing socket inode,
// refused or not, has an unproven owner.
func stoppedPrivateExecutionTarget(path string) (ExecutionTarget, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return ExecutionTarget{state: ExecutionTargetAbsent}, nil
	}
	if err != nil {
		return ExecutionTarget{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("inspect private supervisor endpoint: %w", err))
	}
	return ExecutionTarget{}, fmt.Errorf("%w: private supervisor endpoint exists without a recorded PID", protocol.ErrBinding)
}
