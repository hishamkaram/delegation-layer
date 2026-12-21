package groupmatch

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func Verify(
	pgid int,
	refs []launchidentity.LaunchRef,
	observe func(int) (bool, string, error),
	groupID func(int) (int, error),
) error {
	if len(refs) == 0 {
		return fmt.Errorf("%w: no launch identity for process group %d", scopeerr.ErrUnverifiableLaunch, pgid)
	}
	if observe == nil || groupID == nil {
		return fmt.Errorf("%w: process-group identity observer is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	var observationErr error
	for _, ref := range refs {
		if ref.PGID() != pgid {
			return fmt.Errorf("%w: launch PGID %d does not match target %d", scopeerr.ErrUnverifiableLaunch, ref.PGID(), pgid)
		}
		present, token, err := observe(ref.PID())
		if err != nil {
			observationErr = errors.Join(observationErr, fmt.Errorf("inspect PID %d: %w", ref.PID(), err))
			continue
		}
		if !present || !incarnation.Matches(token, ref.StartToken()) {
			continue
		}
		currentPGID, err := groupID(ref.PID())
		if err != nil {
			observationErr = errors.Join(observationErr, fmt.Errorf("inspect PGID for PID %d: %w", ref.PID(), err))
			continue
		}
		if currentPGID == pgid {
			return nil
		}
	}
	return errors.Join(
		fmt.Errorf("%w: no recorded launch identity currently owns process group %d", scopeerr.ErrUnverifiableLaunch, pgid),
		observationErr,
	)
}

func Present(
	pgid int,
	refs []launchidentity.LaunchRef,
	observe func(int) (bool, string, error),
	groupID func(int) (int, error),
	absent error,
) (bool, error) {
	if len(refs) == 0 || observe == nil || groupID == nil {
		return false, fmt.Errorf("%w: process-group identity observer is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	var observationErr error
	for _, ref := range refs {
		if err := launchidentity.Validate(ref); err != nil || ref.PGID() != pgid {
			return false, fmt.Errorf("%w: launch reference does not belong to process group %d", scopeerr.ErrUnverifiableLaunch, pgid)
		}
		present, token, err := observe(ref.PID())
		if err != nil {
			observationErr = errors.Join(observationErr, fmt.Errorf("inspect PID %d: %w", ref.PID(), err))
			continue
		}
		if !present || !incarnation.Matches(token, ref.StartToken()) {
			continue
		}
		currentPGID, err := groupID(ref.PID())
		if err != nil {
			if errors.Is(err, absent) {
				continue
			}
			observationErr = errors.Join(observationErr, fmt.Errorf("inspect PGID for PID %d: %w", ref.PID(), err))
			continue
		}
		if currentPGID == pgid {
			return true, nil
		}
	}
	return false, observationErr
}
