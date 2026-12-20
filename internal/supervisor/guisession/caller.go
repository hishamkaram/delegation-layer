// Package guisession starts a private runtime owner inside the user's macOS
// GUI login session when the outside caller runs in another security session,
// for example over SSH. Processes inherit their security session, and
// Keychain-backed providers can authenticate only from the GUI session.
//
// The caller relays its exact establishment request through a private request
// directory to a one-shot launchd job in the gui/<uid> domain. The job runs
// delegate-run as a helper that performs the ordinary outside establishment;
// the owner's election makes the helper equivalent to a concurrent local
// caller. The internal relay owns request files under <root>/gui-session.
// The caller stages the request, environment and job. The helper writes a
// create-once claim and result. The reaper removes finished requests.
package guisession

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/helperprocess"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/reaper"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/launchd"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// Launcher submits and withdraws one-shot jobs in the user's GUI login domain.
type Launcher interface {
	// Available succeeds only when the gui/<uid> domain exists.
	Available(ctx context.Context) error
	Submit(ctx context.Context, label, plistPath string) error
	// Remove withdraws the exact job label; an absent label is success.
	Remove(ctx context.Context, label string) error
}

const resultPollInterval = 25 * time.Millisecond

// Params is one outside caller's establishment request. Runner is the
// installed delegate-run executable the job runs as its helper.
type Params struct {
	Root        string
	RootID      string
	UID         int
	Context     infralaunch.LaunchContextReference
	Initial     infrastartup.InitialOperation
	Deadline    time.Time
	Environment []string
	Runner      string
	Launcher    Launcher
	// Report receives cleanup faults that do not change the outcome.
	Report func(error)
}

func (p Params) request(bootID string) relay.Request {
	initial := p.Initial
	if initial.Kind == "" {
		initial.Kind = infrastartup.InitialEnsureOwn
	}
	return relay.Request{Version: relay.Version, Root: p.Root, RootID: p.RootID, UID: p.UID, BootID: bootID, DeadlineUnixNano: p.Deadline.UnixNano(), Context: p.Context, Initial: initial}
}

func (p Params) report(err error) {
	if err != nil && p.Report != nil {
		p.Report(err)
	}
}

// Establish relays the request to a helper in the GUI login session and
// returns the owner it established. ErrUnavailable means no helper ran owner
// work, so the caller may establish locally; every other error means the
// request may have reached a helper and must not be retried another way.
func Establish(ctx context.Context, p Params) (infrapreparation.EstablishedOwner, error) {
	if ctx == nil || p.Launcher == nil || !relay.CleanAbsolute(p.Runner) {
		return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, os.ErrInvalid)
	}
	bootID, err := bootid.Current()
	if err != nil {
		return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	record := p.request(bootID)
	if err = record.Validate(); err != nil {
		return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err = p.Launcher.Available(ctx); err != nil {
		return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	area, err := relay.OpenArea(p.Root, true)
	if err != nil {
		return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { p.report(area.Close()) }()
	p.report(reaper.ReapArea(ctx, area, p.Launcher, time.Now()))
	nonce, err := relay.Stage(area, record, p.Environment, p.Runner)
	if err != nil {
		if nonce != "" {
			p.report(area.RemoveAll(nonce))
		}
		return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	owner, err := submitAndWait(ctx, area, p, nonce)
	// Cleanup outlives the caller's deadline by a bounded grace.
	p.report(reaper.FinishRequest(context.WithoutCancel(ctx), area, p.Launcher, nonce))
	return owner, err
}

func submitAndWait(ctx context.Context, area *os.Root, p Params, nonce string) (infrapreparation.EstablishedOwner, error) {
	dir, err := area.OpenRoot(nonce)
	if err != nil {
		return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { p.report(dir.Close()) }()
	if err = p.Launcher.Submit(ctx, launchd.Label(nonce), filepath.Join(p.Root, relay.AreaName, nonce, relay.PlistName)); err != nil {
		return infrapreparation.EstablishedOwner{}, withdraw(ctx, dir, p.Launcher, nonce, err)
	}
	published, err := waitResult(ctx, dir, p.Deadline)
	if err != nil {
		return infrapreparation.EstablishedOwner{}, err
	}
	if published.Owner != nil {
		return *published.Owner, nil
	}
	if published.StartedNoWork() {
		return infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: GUI session helper reported %s", ErrUnavailable, published.Failure)
	}
	return infrapreparation.EstablishedOwner{}, &EstablishmentFailedError{Reason: published.Reason}
}

// withdraw decides a failed submission. Only an exact withdrawal that leaves
// no helper claim proves that no helper can run owner work.
func withdraw(ctx context.Context, dir *os.Root, launcher Launcher, nonce string, submitErr error) error {
	removeErr := launcher.Remove(ctx, launchd.Label(nonce))
	_, claimed, claimErr := relay.ReadClaim(dir)
	if removeErr == nil && claimErr == nil && !claimed {
		return fmt.Errorf("%w: %w", ErrUnavailable, submitErr)
	}
	return fmt.Errorf("%w: %w", ErrUnresolved, errors.Join(submitErr, removeErr, claimErr))
}

// waitResult polls for the helper's result until the request deadline. A
// claimed helper that exited without a result ends the wait early.
func waitResult(ctx context.Context, dir *os.Root, deadline time.Time) (relay.Result, error) {
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	ticker := time.NewTicker(resultPollInterval)
	defer ticker.Stop()
	for {
		published, found, err := relay.ReadResult(dir)
		if err != nil {
			return relay.Result{}, fmt.Errorf("%w: %w", ErrUnresolved, err)
		}
		if found {
			return published, nil
		}
		if exited, err := helperprocess.Exited(dir); err != nil || exited {
			return finalResult(dir, err)
		}
		select {
		case <-ctx.Done():
			return relay.Result{}, fmt.Errorf("%w: %w", ErrUnresolved, ctx.Err())
		case <-ticker.C:
		}
	}
}

// finalResult rereads after the helper exited, since it publishes and then exits.
func finalResult(dir *os.Root, cause error) (relay.Result, error) {
	published, found, err := relay.ReadResult(dir)
	if err == nil && found {
		return published, nil
	}
	return relay.Result{}, fmt.Errorf("%w: GUI session helper exited without a result: %w", ErrUnresolved, errors.Join(cause, err))
}
