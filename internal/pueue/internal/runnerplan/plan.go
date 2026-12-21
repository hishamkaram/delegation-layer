package runnerplan

import (
	"fmt"
	"sort"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandline"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/workerlaunch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

func runnerCommandGroupMatches(job queuestatus.Job, replacement protocol.RunnerCommandReplacement) bool {
	expectedGroup := "default"
	if replacement.Inspection {
		expectedGroup = (protocol.InspectionIdentity{RootID: replacement.RootID, QueueGroup: replacement.InspectionGroup}).Group()
	}
	return job.Group == expectedGroup
}

func runnerCommandEditableState(state protocol.State) bool {
	return state == protocol.StateQueued || state == protocol.StateStashed
}

func Build(snapshot queuestatus.QueueSnapshot, replacements map[int64]protocol.RunnerCommandReplacement) (map[int64]Plan, error) {
	plans := make(map[int64]Plan, len(replacements))
	for _, job := range snapshot.Jobs {
		replacement, found := replacements[job.ID]
		if !found || !runnerCommandEditableState(job.State) {
			continue
		}
		if job.Label == nil || *job.Label != replacement.Label || !runnerCommandGroupMatches(job, replacement) {
			return nil, protocol.ErrBinding
		}
		if _, current := runnerCommandSupervision(queuestatus.OriginalCommand(job), replacement.NewRunner, replacement); current {
			continue
		}
		plan := Plan{
			RunnerCommandReplacement: replacement,
			group:                    job.Group,
		}
		sourceRunners := make([]string, 0, len(replacement.PreviousManagedRunners)+1)
		sourceRunners = append(sourceRunners, replacement.OldRunner)
		sourceRunners = append(sourceRunners, replacement.PreviousManagedRunners...)
		matched := false
		for _, runner := range sourceRunners {
			supervised, found := runnerCommandSupervision(queuestatus.OriginalCommand(job), runner, replacement)
			if found {
				plan.expected = queuestatus.OriginalCommand(job)
				plan.replacement = Command(replacement.NewRunner, replacement, supervised)
				matched = true
				break
			}
		}
		if !matched {
			return nil, fmt.Errorf("%w: queued task command differs from its saved runner identity", protocol.ErrBinding)
		}
		plans[job.ID] = plan
	}
	return plans, nil
}

func runnerCommandSupervision(command, runner string, replacement protocol.RunnerCommandReplacement) (bool, bool) {
	for _, supervised := range []bool{false, true} {
		if command == Command(runner, replacement, supervised) {
			return supervised, true
		}
	}
	return false, false
}

func Command(runner string, replacement protocol.RunnerCommandReplacement, supervised bool) string {
	launch := protocol.Launch{RunnerExecutable: runner, RootPath: replacement.RootPath, Supervised: supervised}
	if replacement.Inspection {
		return commandline.Command(workerlaunch.Inspection(launch, protocol.InspectionIdentity{TaskID: replacement.TaskID})...)
	}
	return commandline.Command(workerlaunch.Ordinary(launch, replacement.TaskID)...)
}

func Complete(snapshot queuestatus.QueueSnapshot, plan Plan) (bool, error) {
	job, found := Job(snapshot, plan.NumericID)
	if !found || !runnerCommandEditableState(job.State) {
		return true, nil
	}
	if job.Label == nil || *job.Label != plan.Label || job.Group != plan.group {
		return false, protocol.ErrBinding
	}
	return queuestatus.OriginalCommand(job) == plan.replacement, nil
}

func SortedIDs(plans map[int64]Plan) []int64 {
	ids := make([]int64, 0, len(plans))
	for numericID := range plans {
		ids = append(ids, numericID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Edit rechecks the exact saved row before its lease holder invokes the editor.
func Edit(snapshot queuestatus.QueueSnapshot, numericID int64, plan Plan) (expected, replacement string, apply bool, err error) {
	job, found := Job(snapshot, numericID)
	if !found || !runnerCommandEditableState(job.State) {
		return "", "", false, nil
	}
	if job.Label == nil || *job.Label != plan.Label || job.Group != plan.group {
		return "", "", false, protocol.ErrBinding
	}
	if queuestatus.OriginalCommand(job) == plan.replacement {
		return "", "", false, nil
	}
	if queuestatus.OriginalCommand(job) != plan.expected {
		return "", "", false, fmt.Errorf("%w: queued task command changed during runner migration", protocol.ErrBinding)
	}
	return plan.expected, plan.replacement, true, nil
}

func Verify(snapshot queuestatus.QueueSnapshot, plans map[int64]Plan) error {
	for numericID, plan := range plans {
		job, found := Job(snapshot, numericID)
		if found && runnerCommandEditableState(job.State) {
			if job.Label == nil || *job.Label != plan.Label || job.Group != plan.group || queuestatus.OriginalCommand(job) != plan.replacement {
				return fmt.Errorf("%w: queued runner command replacement was not observed", protocol.ErrBinding)
			}
		}
	}
	return nil
}

type Plan struct {
	protocol.RunnerCommandReplacement
	group       string
	expected    string
	replacement string
}

func Job(snapshot queuestatus.QueueSnapshot, id int64) (queuestatus.Job, bool) {
	for _, job := range snapshot.Jobs {
		if job.ID == id {
			return job, true
		}
	}
	return queuestatus.Job{}, false
}
