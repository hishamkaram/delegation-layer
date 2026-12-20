//go:build linux

package lifetime

import (
	"context"
	"errors"
	"os"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/cgroupfs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/placementobs"
)

func ObserveFixturePlacement(ctx context.Context, pid int, _ string) (placementobs.Observation, error) {
	result := placementobs.Observation{PID: pid}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	parsed, err := procstat.Parse(data)
	if err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	snapshot := linuxCensusSnapshot(parsed)
	result.Present, result.StartToken = !parsed.Zombie, snapshot.StartToken
	result.ParentPID, result.GroupID, result.SessionID = snapshot.ParentPID, snapshot.PGID, snapshot.SessionID
	data, err = os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if errors.Is(err, os.ErrNotExist) {
		result.Present = false
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	result.Cgroup, err = cgroupfs.Membership(data)
	if err == nil && result.Present {
		ref, refErr := processidentity.NewProcessRef(pid, result.StartToken)
		if refErr != nil {
			return result, refErr
		}
		result.Present, err = processwatch.ProcessPresent(ref)
	}
	return result, err
}
