package pueue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sync"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/daemonlaunch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/daemonsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// DaemonStartGuard owns placement authorization for one synchronous start.
// Implementations must invoke start synchronously, at most once, and return its error.
// Pueue retains executable selection, identity verification, readiness and Wait.
type DaemonStartGuard interface {
	GuardDaemonStart(ctx context.Context, operationRoot string, start func() error) error
}

// DaemonWaitOwner observes completion of the exact child owned by Pueue.
// The PID is diagnostic identity, not scheduling or process-mutation authority.
// Registering a handle never transfers Wait ownership or joins Client.Close.
type DaemonWaitOwner interface {
	RegisterDaemonWait(root string, pid int, done <-chan struct{}) error
}

// DaemonWaitBirthOwner optionally records the canonical starter's immutable
// before-reap identity future alongside its actual Wait completion. The getter
// never waits, rereads a PID, or transfers ownership of the child.
type DaemonWaitBirthOwner interface {
	DaemonWaitOwner
	RegisterDaemonWaitBirth(root string, pid int, done <-chan struct{}, birth func() (processidentity.ProcessRef, bool, error)) error
}

// DaemonWaitCustodyOwner checks the same live resident's exact registered
// subject. Missing/unfinished birth evidence grants no initial restart custody.
type DaemonWaitCustodyOwner interface {
	DaemonWaitOwner
	RequireDaemonWaitCustody(ctx context.Context, root string, expected processidentity.ProcessRef) error
}

// DaemonWaitRestartCustodyOwner extends exact custody for restart (#215).
// qualified=true means the daemon's Wait is stranded in serving-released live
// predecessors: the caller must prove the daemon's identity through its
// authenticated endpoint and, after the daemon closes, require historical
// closure before any successor Start. It never transfers or adopts the Wait.
// Historical closure returns an error tagged HistoricalDaemonWaitPending while
// any same-boot predecessor remains live.
type DaemonWaitRestartCustodyOwner interface {
	DaemonWaitCustodyOwner
	RequireRuntimeRestartCustody(ctx context.Context, root string, expected processidentity.ProcessRef) (qualified bool, err error)
	RequireRuntimeRestartHistoricalClosure(ctx context.Context, root string) error
}

// DaemonWaitSettlementOwner supplies exhaustive root-scoped custody knowledge.
// owned=true reports the actual matching Start/Wait, including a retired live
// owner; closed is its real Wait completion. owned=false is allowed only after
// proving no live custodian can hold that predecessor. Unknown returns error.
// A completed predecessor witness is never invalidated by a successor's Wait.
type DaemonWaitSettlementOwner interface {
	DaemonWaitOwner
	ObserveDaemonWait(context.Context, string, processidentity.ProcessRef) (owned bool, closed bool, err error)
}

// DaemonWaitQuiescenceOwner supplies root-wide negative custody knowledge
// before a cold predecessor Start. It must reject any unfinished current Wait
// and any possible historical custodian, with registration serialized by the
// caller's actual bootstrap EX. Missing PID/registration alone is not closure.
type DaemonWaitQuiescenceOwner interface {
	DaemonWaitOwner
	RequireRootDaemonWaitQuiescence(context.Context, string) error
}

func startDaemon(ctx context.Context, operationRoot, executable, configPath, base string, options Options) error {
	_, err := startDaemonWithAuthorization(ctx, operationRoot, executable, configPath, base, options, nil)
	return err
}

type privateDaemonStartAuthorization interface {
	authorizeStart(context.Context, string) error
}

// Both lifecycle owners lend only their exact accepted Start to the canonical
// starter. Start/Wait, before-reap birth and error retention stay here.
func startDaemonWithAuthorization(ctx context.Context, operationRoot, executable, configPath, base string, options Options, scope privateDaemonStartAuthorization) (privateDaemonStart, error) {
	if scope == nil {
		if err := refusePendingPrivateRestart(operationRoot); err != nil {
			return privateDaemonStart{}, err
		}
	}
	if scope != nil {
		if err := scope.authorizeStart(ctx, operationRoot); err != nil {
			return privateDaemonStart{}, err
		}
	}
	selected, err := installedpath.Canonical(executable)
	if err != nil || selected != executable {
		return privateDaemonStart{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	cmd := exec.Command(executable, "-c", configPath)
	cmd.Dir = base
	cmd.Env = controlenv.ForCommand(options.Environment)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err = daemonlaunch.Configure(cmd); err != nil {
		return privateDaemonStart{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("prepare private pueued launch: %w", err))
	}
	session, sampled := daemonsession.Sample()
	started, guardErr := guardedDaemonStart(ctx, operationRoot, configPath, cmd, options.DaemonStartGuard, options.ReportDiagnostic)
	if started.done == nil {
		return started, guardErr
	}
	if sampled {
		publishStartedRuntimeSession(ctx, operationRoot, started, session, options.ReportDiagnostic)
	}
	if owner, ok := options.DaemonWaitOwner.(DaemonWaitBirthOwner); ok {
		return started, errors.Join(guardErr, owner.RegisterDaemonWaitBirth(operationRoot, cmd.Process.Pid, started.done, started.birth))
	}
	if options.DaemonWaitOwner != nil {
		return started, errors.Join(guardErr, options.DaemonWaitOwner.RegisterDaemonWait(operationRoot, cmd.Process.Pid, started.done))
	}
	return started, guardErr
}

// publishStartedRuntimeSession records the starter's session for the exact
// child once its before-reap birth is known. The record is advisory: a missing
// birth or write fault is reported and never alters Start or the sole Wait.
func publishStartedRuntimeSession(ctx context.Context, operationRoot string, started privateDaemonStart, session macsession.Observation, report func(error)) {
	select {
	case <-started.birthReady:
	case <-ctx.Done():
		reportDiagnostic(report, fmt.Errorf("private runtime session not recorded: %w", ctx.Err()))
		return
	}
	birth, ready, err := started.birth()
	if err != nil || !ready {
		reportDiagnostic(report, errors.Join(errors.New("private runtime session not recorded: daemon birth unavailable"), err))
		return
	}
	if err = daemonsession.Publish(operationRoot, birth.PID(), session); err != nil {
		reportDiagnostic(report, fmt.Errorf("private runtime session not recorded: %w", err))
	}
}

type privateDaemonStart struct {
	attempted bool
	// Only the live canonical callback can know that no child was created.
	notStarted bool
	done       <-chan struct{}
	birthReady <-chan struct{}
	birth      func() (processidentity.ProcessRef, bool, error)
}

// guardedDaemonStart owns callback lifetime and the sole Wait after successful Start.
func guardedDaemonStart(ctx context.Context, operationRoot, configPath string, cmd *exec.Cmd, guard DaemonStartGuard, report func(error)) (privateDaemonStart, error) {
	if ctx == nil {
		return privateDaemonStart{}, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return privateDaemonStart{}, err
	}
	if !filepath.IsAbs(operationRoot) || filepath.Clean(operationRoot) != operationRoot {
		return privateDaemonStart{}, protocol.ErrConfiguration
	}
	if _, private := supervisorroot.ForConfig(configPath); private && !supervisorroot.IsPrivateConfig(operationRoot, configPath) {
		return privateDaemonStart{}, protocol.ErrConfiguration
	}
	if filepath.Base(configPath) == recoverybinding.ConfigName && configPath != recoverybinding.ConfigPath(operationRoot) {
		return privateDaemonStart{}, protocol.ErrConfiguration
	}
	if guard == nil {
		return privateDaemonStart{}, ErrInfrastructureOwnerRequired
	}
	var mu sync.Mutex
	called, active := false, true
	var started privateDaemonStart
	var startErr, contractErr error
	start := func() error {
		mu.Lock()
		defer mu.Unlock()
		if !active || called {
			contractErr = ErrInfrastructureOwnerRequired
			return ErrInfrastructureOwnerRequired
		}
		called = true
		started, startErr = startPrivateDaemonCommand(ctx, cmd, report)
		return startErr
	}
	guardErr := guard.GuardDaemonStart(ctx, operationRoot, start)
	mu.Lock()
	defer mu.Unlock()
	active = false
	if !called {
		return privateDaemonStart{}, errors.Join(guardErr, ErrInfrastructureOwnerRequired)
	}
	started.attempted = called
	return started, errors.Join(guardErr, startErr, contractErr)
}

// A synchronous Start failure proves no child exists only to this live owner.
// Once Start succeeds, the canonical before-reap birth and sole Wait own it.
func startPrivateDaemonCommand(ctx context.Context, cmd *exec.Cmd, report func(error)) (privateDaemonStart, error) {
	if err := ctx.Err(); err != nil {
		return privateDaemonStart{notStarted: true}, err
	}
	if err := cmd.Start(); err != nil {
		return privateDaemonStart{notStarted: true}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("start private pueued: %w", err))
	}
	return startDaemonWait(cmd, report, processwatch.ObserveStartedProcess), nil
}

// Called immediately after successful Start, this owner launches the sole Wait.
// Birth is captured before that first Wait, including a fast unreaped exit.
// Both futures are independent of consumers and diagnostic log delivery.
func startDaemonWait(cmd *exec.Cmd, report func(error), observeBirth func(int) (processidentity.ProcessRef, error)) privateDaemonStart {
	done := make(chan struct{})
	birthReady := make(chan struct{})
	var birth processidentity.ProcessRef
	var birthErr error
	go func() {
		if observeBirth == nil {
			birthErr = errors.New("private daemon birth observer is unavailable")
		} else {
			birth, birthErr = observeBirth(cmd.Process.Pid)
		}
		close(birthReady)
		waitErr := cmd.Wait()
		close(done)
		if birthErr != nil {
			reportDiagnostic(report, fmt.Errorf("private daemon birth observation failed: %w", birthErr))
		}
		if waitErr != nil {
			reportDiagnostic(report, fmt.Errorf("private daemon exited: %w", waitErr))
		}
	}()
	return privateDaemonStart{done: done, birthReady: birthReady, birth: func() (processidentity.ProcessRef, bool, error) {
		select {
		case <-birthReady:
			return birth, true, birthErr
		default:
			return processidentity.ProcessRef{}, false, nil
		}
	}}
}
