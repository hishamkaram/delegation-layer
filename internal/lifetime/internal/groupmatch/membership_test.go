//go:build linux || darwin

package groupmatch

import (
	"errors"
	"testing"

	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func TestProcessGroupIdentityAllowsHistoricalPIDReuseWithCurrentRecordedOwner(t *testing.T) {
	const pid = 4242
	stale, err := launchidentity.NewLaunchRef(pid, "old-incarnation", pid)
	if err != nil {
		t.Fatal(err)
	}
	current, err := launchidentity.NewLaunchRef(pid, "current-incarnation", pid)
	if err != nil {
		t.Fatal(err)
	}
	if err = Verify(
		pid,
		[]launchidentity.LaunchRef{stale, current},
		func(observedPID int) (bool, string, error) {
			if observedPID != pid {
				t.Fatalf("observed PID = %d, want %d", observedPID, pid)
			}
			return true, "current-incarnation", nil
		},
		func(observedPID int) (int, error) {
			if observedPID != pid {
				t.Fatalf("group PID = %d, want %d", observedPID, pid)
			}
			return pid, nil
		},
	); err != nil {
		t.Fatalf("current recorded owner rejected after PID reuse: %v", err)
	}
}

func TestProcessGroupIdentityFailsClosedWhenOnlyHistoricalIdentityRemains(t *testing.T) {
	const pid = 4343
	stale, err := launchidentity.NewLaunchRef(pid, "old-incarnation", pid)
	if err != nil {
		t.Fatal(err)
	}
	err = Verify(
		pid,
		[]launchidentity.LaunchRef{stale},
		func(int) (bool, string, error) { return true, "unrecorded-incarnation", nil },
		func(int) (int, error) { return pid, nil },
	)
	if !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("historical-only identity error = %v, want ErrUnverifiableLaunch", err)
	}
}
