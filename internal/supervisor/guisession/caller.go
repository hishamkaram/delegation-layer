package guisession

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

const (
	resultPollInterval = 25 * time.Millisecond
	// helperExitGrace bounds the wait for a helper that already published its
	// result; a slower exit leaves the request to the next reaper.
	helperExitGrace = 2 * time.Second
)

// Params is one outside caller's establishment request. Runner is the
// installed delegate-run executable the job runs as its helper.
type Params struct {
	Root        string
	RootID      string
	UID         int
	Context     infrastructure.LaunchContextReference
	Initial     infrastructure.InitialOperation
	Deadline    time.Time
	Environment []string
	Runner      string
	Launcher    Launcher
	// Report receives cleanup faults that do not change the outcome.
	Report func(error)
}

func (p Params) request(bootID string) request {
	initial := p.Initial
	if initial.Kind == "" {
		initial.Kind = infrastructure.InitialEnsureOwn
	}
	return request{Version: wireVersion, Root: p.Root, RootID: p.RootID, UID: p.UID, BootID: bootID, DeadlineUnixNano: p.Deadline.UnixNano(), Context: p.Context, Initial: initial}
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
func Establish(ctx context.Context, p Params) (infrastructure.EstablishedOwner, error) {
	if ctx == nil || p.Launcher == nil || !cleanAbsolute(p.Runner) {
		return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, os.ErrInvalid)
	}
	bootID, err := lifetime.BootID()
	if err != nil {
		return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	record := p.request(bootID)
	if err = record.validate(); err != nil {
		return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err = p.Launcher.Available(ctx); err != nil {
		return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	area, err := openArea(p.Root, true)
	if err != nil {
		return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { p.report(area.Close()) }()
	p.report(reapArea(ctx, area, p.Launcher, time.Now()))
	nonce, err := stageRequest(area, p, record)
	if err != nil {
		if nonce != "" {
			p.report(area.RemoveAll(nonce))
		}
		return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	owner, err := submitAndWait(ctx, area, p, nonce)
	// Cleanup outlives the caller's deadline by a bounded grace.
	p.report(finishRequest(context.WithoutCancel(ctx), area, p.Launcher, nonce))
	return owner, err
}

// stageRequest writes the complete request before any job can read it.
func stageRequest(area *os.Root, p Params, record request) (nonce string, resultErr error) {
	nonce, err := newNonce()
	if err != nil {
		return "", err
	}
	if err = area.Mkdir(nonce, 0o700); err != nil {
		return "", err
	}
	dir, err := area.OpenRoot(nonce)
	if err != nil {
		return nonce, err
	}
	defer func() { resultErr = errors.Join(resultErr, dir.Close()) }()
	environment, err := encodeEnvironment(p.Environment)
	if err != nil {
		return nonce, err
	}
	requestDir := filepath.Join(p.Root, areaName, nonce)
	job, err := renderJob(label(nonce), p.Runner, requestDir)
	if err != nil {
		return nonce, err
	}
	if err = writeRecord(dir, requestName, record); err != nil {
		return nonce, err
	}
	if err = writeOnce(dir, environmentName, environment); err != nil {
		return nonce, err
	}
	return nonce, writeOnce(dir, plistName, job)
}

func submitAndWait(ctx context.Context, area *os.Root, p Params, nonce string) (infrastructure.EstablishedOwner, error) {
	dir, err := area.OpenRoot(nonce)
	if err != nil {
		return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { p.report(dir.Close()) }()
	if err = p.Launcher.Submit(ctx, label(nonce), filepath.Join(p.Root, areaName, nonce, plistName)); err != nil {
		return infrastructure.EstablishedOwner{}, withdraw(ctx, dir, p.Launcher, nonce, err)
	}
	published, err := waitResult(ctx, dir, p.Deadline)
	if err != nil {
		return infrastructure.EstablishedOwner{}, err
	}
	if published.Owner != nil {
		return *published.Owner, nil
	}
	if published.startedNoWork() {
		return infrastructure.EstablishedOwner{}, fmt.Errorf("%w: GUI session helper reported %s", ErrUnavailable, published.Failure)
	}
	return infrastructure.EstablishedOwner{}, &EstablishmentFailedError{Reason: published.Reason}
}

// withdraw decides a failed submission. Only an exact withdrawal that leaves
// no helper claim proves that no helper can run owner work.
func withdraw(ctx context.Context, dir *os.Root, launcher Launcher, nonce string, submitErr error) error {
	removeErr := launcher.Remove(ctx, label(nonce))
	_, claimed, claimErr := readClaim(dir)
	if removeErr == nil && claimErr == nil && !claimed {
		return fmt.Errorf("%w: %w", ErrUnavailable, submitErr)
	}
	return fmt.Errorf("%w: %w", ErrUnresolved, errors.Join(submitErr, removeErr, claimErr))
}

// waitResult polls for the helper's result until the request deadline. A
// claimed helper that exited without a result ends the wait early.
func waitResult(ctx context.Context, dir *os.Root, deadline time.Time) (result, error) {
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	ticker := time.NewTicker(resultPollInterval)
	defer ticker.Stop()
	for {
		published, found, err := readResult(dir)
		if err != nil {
			return result{}, fmt.Errorf("%w: %w", ErrUnresolved, err)
		}
		if found {
			return published, nil
		}
		if exited, err := claimedHelperExited(dir); err != nil || exited {
			return finalResult(dir, err)
		}
		select {
		case <-ctx.Done():
			return result{}, fmt.Errorf("%w: %w", ErrUnresolved, ctx.Err())
		case <-ticker.C:
		}
	}
}

// finalResult rereads after the helper exited, since it publishes and then exits.
func finalResult(dir *os.Root, cause error) (result, error) {
	published, found, err := readResult(dir)
	if err == nil && found {
		return published, nil
	}
	return result{}, fmt.Errorf("%w: GUI session helper exited without a result: %w", ErrUnresolved, errors.Join(cause, err))
}

func claimedHelperExited(dir *os.Root) (bool, error) {
	recorded, claimed, err := readClaim(dir)
	if err != nil || !claimed {
		return false, err
	}
	present, err := helperPresent(recorded)
	return !present, err
}

func helperPresent(recorded claim) (bool, error) {
	bootID, err := lifetime.BootID()
	if err != nil {
		return true, err
	}
	if lifetime.CompareBootIDs(recorded.BootID, bootID) == lifetime.BootDifferent {
		return false, nil
	}
	ref, err := lifetime.NewProcessRef(recorded.PID, recorded.StartToken)
	if err != nil {
		return true, err
	}
	return lifetime.ProcessPresent(ref)
}

// finishRequest removes this caller's request once its helper is gone. A
// helper still exiting leaves the request to the next reaper.
func finishRequest(parent context.Context, area *os.Root, launcher Launcher, nonce string) error {
	ctx, cancel := context.WithTimeout(parent, helperExitGrace)
	defer cancel()
	dir, err := area.OpenRoot(nonce)
	if err != nil {
		return err
	}
	recorded, claimed, claimErr := readClaim(dir)
	err = dir.Close()
	if claimErr == nil && claimed {
		if ref, refErr := lifetime.NewProcessRef(recorded.PID, recorded.StartToken); refErr == nil {
			// Absence wait is advisory here; the reaper rechecks presence.
			err = errors.Join(err, ignoreDeadline(lifetime.WaitProcessAbsent(ctx, ref)))
		}
	}
	_, reapErr := reapRequest(ctx, area, launcher, nonce, time.Now(), true)
	return errors.Join(err, reapErr)
}

func ignoreDeadline(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

// reapArea removes finished requests left by earlier callers.
func reapArea(ctx context.Context, area *os.Root, launcher Launcher, now time.Time) error {
	directory, err := area.Open(".")
	if err != nil {
		return err
	}
	names, err := directory.Readdirnames(-1)
	err = errors.Join(err, directory.Close())
	for _, name := range names {
		if !validNonce(name) {
			continue
		}
		_, reapErr := reapRequest(ctx, area, launcher, name, now, false)
		err = errors.Join(err, reapErr)
	}
	return err
}

// requestState is the reaper's observation of one request directory.
type requestState struct {
	expired       bool // the deadline passed, or an unreadable request is orphaned
	claimed       bool
	helperPresent bool
}

// removable is the reaper rule: its caller can no longer read the request,
// and no helper may still be running for it. A published result does not end
// another caller's wait; only that caller or the deadline does.
func (s requestState) removable() bool {
	return s.expired && (!s.claimed || !s.helperPresent)
}

func reapRequest(ctx context.Context, area *os.Root, launcher Launcher, nonce string, now time.Time, own bool) (bool, error) {
	state, err := observeRequest(area, nonce, now)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// The caller's own request is removable before its deadline: it has
	// finished waiting.
	if own {
		state.expired = true
	}
	if !state.removable() {
		return false, nil
	}
	if err = launcher.Remove(ctx, label(nonce)); err != nil {
		return false, err
	}
	return true, area.RemoveAll(nonce)
}

func observeRequest(area *os.Root, nonce string, now time.Time) (_ requestState, resultErr error) {
	dir, err := area.OpenRoot(nonce)
	if err != nil {
		return requestState{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, dir.Close()) }()
	var state requestState
	if record, requestErr := readRequest(dir); requestErr == nil {
		state.expired = !now.Before(record.deadline())
	} else {
		info, statErr := area.Lstat(nonce)
		if statErr != nil {
			return requestState{}, statErr
		}
		state.expired = now.Sub(info.ModTime()) > orphanAge
	}
	recorded, claimed, err := readClaim(dir)
	if err != nil {
		// An unreadable claim may belong to a live helper; keep the request.
		return requestState{claimed: true, helperPresent: true}, nil
	}
	state.claimed = claimed
	if claimed {
		present, presentErr := helperPresent(recorded)
		state.helperPresent = present || presentErr != nil
	}
	return state, nil
}
