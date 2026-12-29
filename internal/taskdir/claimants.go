package taskdir

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// SessionClaimantsContext lists the tasks that claimed one conversation, oldest
// claim first. It takes no lock and creates nothing, so a conversation nobody
// claimed is an empty list. A claim that cannot be read still names its task;
// that task has no claim time and sorts last. A claim proves use of the
// conversation, not which task was continued: only the claimant's own request
// says that.
func (td *TaskDir) SessionClaimantsContext(ctx context.Context, provider, conversation string) ([]taskfacts.SessionClaimant, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir := td.sessionDirectory(provider, conversation)
	folder, err := td.store.openDir(dir)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names, err := folder.Readdirnames(-1)
	if err = errors.Join(err, folder.Close()); err != nil {
		return nil, err
	}
	var claimants []taskfacts.SessionClaimant
	for _, name := range names {
		id, named := strings.CutSuffix(name, sessionClaimSuffix)
		if !named || recordid.ValidateTaskID(id) != nil {
			continue
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		claimants = append(claimants, taskfacts.SessionClaimant{TaskID: id, ClaimedAt: td.claimTime(dir, id, provider, conversation)})
	}
	slices.SortFunc(claimants, taskfacts.CompareSessionClaimants)
	return claimants, nil
}

// claimTime is zero for a claim that cannot be read or proven.
func (td *TaskDir) claimTime(dir, id, provider, conversation string) time.Time {
	claim, err := td.readClaim(dir, id, provider, conversation)
	if err != nil {
		return time.Time{}
	}
	claimed, err := time.Parse(time.RFC3339Nano, claim.ClaimedAt)
	if err != nil {
		return time.Time{}
	}
	return claimed
}

// ReadTaskRequestContext reads another task's immutable request without its
// locks. A retired task reports ErrTaskPruned.
func (s *Store) ReadTaskRequestContext(ctx context.Context, id string) (*taskspec.TaskRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	td := &TaskDir{store: s, TaskID: id, Dir: filepath.Join(s.Root, "tasks", id)}
	request, err := td.RecordedRequest()
	return request, s.ClassifyTaskAbsence(ctx, id, err)
}
