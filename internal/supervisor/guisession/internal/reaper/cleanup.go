package reaper

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/helperprocess"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/launchd"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const (
	// helperExitGrace bounds the wait for a helper that already published its
	// result; a slower exit leaves the request to the next reaper.
	helperExitGrace = 2 * time.Second
	// orphanAge bounds the period where an unreadable request may still be staged.
	orphanAge = 10 * time.Minute
)

// Remover withdraws only the named helper job.
type Remover interface {
	Remove(context.Context, string) error
}

// FinishRequest removes this caller's request once its helper is gone. A
// helper still exiting leaves the request to the next reaper.
func FinishRequest(parent context.Context, area *os.Root, launcher Remover, nonce string) error {
	ctx, cancel := context.WithTimeout(parent, helperExitGrace)
	defer cancel()
	dir, err := area.OpenRoot(nonce)
	if err != nil {
		return err
	}
	recorded, claimed, claimErr := relay.ReadClaim(dir)
	err = dir.Close()
	if claimErr == nil && claimed {
		if ref, refErr := processidentity.NewProcessRef(recorded.PID, recorded.StartToken); refErr == nil {
			// Absence wait is advisory here; the reaper rechecks presence.
			err = errors.Join(err, ignoreDeadline(processwatch.WaitProcessAbsent(ctx, ref)))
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

// ReapArea removes finished requests left by earlier callers.
func ReapArea(ctx context.Context, area *os.Root, launcher Remover, now time.Time) error {
	directory, err := area.Open(".")
	if err != nil {
		return err
	}
	names, err := directory.Readdirnames(-1)
	err = errors.Join(err, directory.Close())
	for _, name := range names {
		if !relay.ValidNonce(name) {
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

func reapRequest(ctx context.Context, area *os.Root, launcher Remover, nonce string, now time.Time, own bool) (bool, error) {
	state, err := observeRequest(area, nonce, now)
	if prooferr.DecisionIs(err, fs.ErrNotExist) {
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
	if err = launcher.Remove(ctx, launchd.Label(nonce)); err != nil {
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
	if record, requestErr := relay.ReadRequest(dir); requestErr == nil {
		state.expired = !now.Before(record.Deadline())
	} else {
		info, statErr := area.Lstat(nonce)
		if statErr != nil {
			return requestState{}, statErr
		}
		state.expired = now.Sub(info.ModTime()) > orphanAge
	}
	recorded, claimed, err := relay.ReadClaim(dir)
	if err != nil {
		// An unreadable claim may belong to a live helper; keep the request.
		return requestState{claimed: true, helperPresent: true}, nil
	}
	state.claimed = claimed
	if claimed {
		present, presentErr := helperprocess.Present(recorded)
		state.helperPresent = present || presentErr != nil
	}
	return state, nil
}
