package host

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	hostproc "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/process"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/cadence"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/maintenance"
	hostprobe "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/probe"
	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/jonboulle/clockwork"
)

// service is the sole writer of host state. Pipe readers and control handlers
// return immutable messages. Only an exact successful Wait permits replacement.
type service struct {
	installation *hostprobe.Probe
	config       Config
	clock        clockwork.Clock
	journal      *taskdir.ControlDir
	endpoint     *endpoint
	epoch        hostjournal.Epoch
	status       protocol.Status
	child        *childProcess
	requests     chan controlRequest
	serverDone   chan error
	cancelServer context.CancelFunc
	readyAt      time.Time
	readiness    clockwork.Timer
	retry        clockwork.Timer
	failures     int
	permanent    bool
	stopIntent   *hostjournal.Stop
	pausing      bool
	transfer     *retentionTransfer
	retention    cadence.Loop
}

func Serve(ctx context.Context, config Config) error {
	return serve(ctx, config, clockwork.NewRealClock(), os.Stat)
}

func serve(ctx context.Context, config Config, clock clockwork.Clock, stat func(string) (os.FileInfo, error)) (resultErr error) {
	if ctx == nil || config.Store == nil || !filepath.IsAbs(config.Executable) || !filepath.IsAbs(config.RunnerExecutable) || !filepath.IsAbs(config.Directory) || config.Environment == nil {
		return fmt.Errorf("scheduler host requires an existing root and explicit executable, selected runner, context, cwd and environment")
	}
	config.Args, config.Environment = slices.Clone(config.Args), slices.Clone(config.Environment)
	lease, err := acquireServeLease(ctx, config.Store)
	if err != nil {
		return err
	}
	// Registered first: H is released last, after every owner below has joined.
	defer func() { resultErr = errors.Join(resultErr, lease.Close()) }()
	journal, err := config.Store.OpenSchedulerHostContext(ctx, true)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	s := &service{config: config, clock: clock, journal: journal, requests: make(chan controlRequest, 1), serverDone: make(chan error, 1)}
	if err = s.prepare(ctx); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, s.close(context.WithoutCancel(ctx))) }()
	serverCtx, cancelServer := context.WithCancel(context.WithoutCancel(ctx))
	s.cancelServer = cancelServer
	go s.endpoint.accept(serverCtx, s.epoch, s.requests, s.serverDone)
	s.installation = hostprobe.New(config.Executable, config.RunnerExecutable, stat)
	s.installation.Start()
	if s.config.Upgrade != nil {
		if err := installationStatus(s.config.Upgrade.Pending(s.config.Store.Root)); err != nil {
			return err
		}
	}
	return s.run(ctx)
}

func (s *service) prepare(ctx context.Context) (resultErr error) {
	sequence, err := hostjournal.NextSequence(ctx, s.journal)
	if err != nil {
		return err
	}
	epoch, err := randomid.NewRandomID()
	if err != nil {
		return err
	}
	host, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return err
	}
	endpoint, err := newEndpoint()
	if err != nil {
		return err
	}
	s.endpoint = endpoint
	s.epoch = hostjournal.Epoch{Protocol: protocol.ProtocolVersion, RootID: s.config.Store.RootID, Sequence: sequence, Epoch: epoch, Host: hostproc.Identity(host), UID: os.Geteuid(), Endpoint: endpoint.path}
	if err = s.prepareRetention(ctx); err != nil {
		return errors.Join(err, endpoint.close())
	}
	if _, err = hostjournal.Publish(ctx, s.journal, hostjournal.EpochName(sequence), s.epoch); err != nil {
		return errors.Join(err, endpoint.close())
	}
	s.status = protocol.Status{State: "starting", Epoch: epoch, Protocol: protocol.ProtocolVersion, Host: s.epoch.Host}
	return nil
}

func (s *service) retentionOwner() (maintenance.Owner, func() (bool, error), error) {
	owner := maintenance.Owner{RootID: s.epoch.RootID, Epoch: s.epoch.Epoch}
	var hold func() (bool, error)
	if u := s.config.Upgrade; u != nil {
		if u.Pending == nil {
			return owner, nil, protocol.ErrIdentity
		}
		pending := u.MaintenancePending
		if pending == nil {
			pending = u.Pending
		}
		hold = func() (bool, error) { return pending(s.config.Store.Root) }
		if u.Handoff != nil {
			var err error
			owner.Operation, owner.Prior, owner.Source, err = u.Handoff()
			if err != nil {
				return owner, nil, err
			}
			if owner.Operation == "" || owner.Prior == "" {
				return owner, nil, protocol.ErrIdentity
			}
		} else if err := installationStatus(hold()); err != nil {
			return owner, nil, err
		}
	}
	return owner, hold, nil
}

func (s *service) prepareRetention(ctx context.Context) error {
	owner, hold, err := s.retentionOwner()
	if err != nil {
		return err
	}
	request := s.config.Retention
	session, err := maintenance.Prepare(ctx, s.journal, owner, request)
	if err != nil {
		problem := maintenance.Problem(err)
		if owner.Prior != "" || request.Disable || request.Save || request.OlderThan != "" || ctx.Err() != nil {
			return problem
		}
		s.retention = cadence.Unavailable(problem.ReasonCode)
		return nil
	}
	if owner.Prior != "" {
		if err = hostjournal.PublishReplacement(ctx, s.journal, s.epoch, owner.Operation, owner.Prior); err != nil {
			return err
		}
	}
	if err = session.Publish(ctx); err != nil {
		return maintenance.WriteFailure(err)
	}
	s.retention = cadence.New(session, s.clock, hold)
	return nil
}

func (s *service) run(ctx context.Context) error {
	s.launch(ctx)
	s.retention.Start(ctx)
	for {
		s.advancePause(ctx)
		var events <-chan childEvent
		var waited <-chan error
		if s.child != nil {
			events, waited = s.child.control.events, s.child.wait
		}
		select {
		case <-ctx.Done():
			return s.endSession(ctx)
		case request := <-s.requests:
			stop, err := s.control(ctx, request)
			if stop {
				return err
			}
		case event := <-events:
			s.childEvent(ctx, event)
		case err := <-waited:
			s.exited(err)
		case <-timerChannel(s.readiness):
			s.readiness.Stop()
			s.readiness = nil
			s.status.State, s.status.LastError = "degraded", "readiness_timeout"
		case <-timerChannel(s.retry):
			s.retry.Stop()
			s.retry = nil
			s.launch(ctx)
		case result := <-s.retention.Results():
			s.retention.Finish(result)
		case err := <-s.transfer.result():
			s.finishTransfer(err)
		case <-s.retention.Ticks():
			s.retention.Tick(ctx)
		}
	}
}

// The control path always fences explicit stops. Losing a recovering
// session must still join all owners, without fabricating a user stop.
func (s *service) endSession(ctx context.Context) error {
	u := s.config.Upgrade
	explicit := u != nil && u.Interrupted != nil && u.Interrupted(ctx)
	if s.pausing && !explicit {
		return nil
	}
	var checkErr error
	if !explicit && u != nil && u.RecoverySessionLost != nil {
		var lost bool
		lost, checkErr = u.RecoverySessionLost(ctx, s.config.Store.Root)
		if lost && checkErr == nil {
			return nil
		}
	}
	_, err := s.fenceStop(context.WithoutCancel(ctx))
	return errors.Join(checkErr, err)
}

func (s *service) launch(ctx context.Context) {
	if s.permanent || s.status.StopAccepted || s.pausing {
		return
	}
	if s.status.Attempt == math.MaxUint64 {
		s.degrade("attempt_exhausted")
		return
	}
	s.status.Attempt++
	s.status.State, s.status.NextRetryAt = "starting", nil
	s.readyAt = time.Time{}
	if err := validateStore(ctx, s.config.Store); err != nil {
		s.degrade("root_identity_fault")
		return
	}
	intent := hostjournal.Attempt{RootID: s.epoch.RootID, Epoch: s.epoch.Epoch, Attempt: s.status.Attempt}
	name := hostjournal.AttemptIntentName(s.epoch.Sequence, s.status.Attempt)
	if _, err := hostjournal.Publish(ctx, s.journal, name, intent); err != nil {
		s.degrade("storage_fault")
		return
	}
	child, err := startChild(s.config)
	s.child = child
	if child == nil {
		s.scheduleRetry("child_start_failed", 0)
		return
	}
	intent.Child = child.identity
	if err == nil {
		_, err = hostjournal.Publish(ctx, s.journal, hostjournal.AttemptName(s.epoch.Sequence, s.status.Attempt), intent)
	}
	if err != nil {
		s.degrade("child_registration_failed")
		if closeErr := child.control.stopSending(); closeErr != nil {
			s.status.LastError = "child_channel_close_failed"
		}
		return
	}
	hello := s.binding("hello")
	if err = hostwire.Write(child.control.writer, hello); err != nil {
		s.status.State, s.status.LastError = "degraded", "child_channel_failed"
	}
	s.readiness = s.clock.NewTimer(10 * time.Second)
}

func timerChannel(timer clockwork.Timer) <-chan time.Time {
	if timer == nil {
		return nil
	}
	return timer.Chan()
}
