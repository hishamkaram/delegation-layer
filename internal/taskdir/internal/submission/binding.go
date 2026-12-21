package submission

import (
	"fmt"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

func MatchesSupervisor(ref supervisorref.SupervisorRef, meta *taskmeta.MetaRecord) bool {
	return ref == meta.SupervisorConfig
}

func Validate(r *tasksubmit.SubmitRecord, root, id, spec, hash string, meta *taskmeta.MetaRecord) error {
	if err := tasksubmit.ValidateSubmitRecord(r); err != nil {
		return recordfault.Content(err)
	}
	if r.RootID != root || r.TaskID != id || r.SpecSHA256 != spec || r.MetaSHA256 != hash || !MatchesSupervisor(r.Supervisor, meta) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func Label(root, id string) string { return fmt.Sprintf("delegate:%s:%s", root, id) }

func Candidate(root, id, specHash, metaHash string, supervisor supervisorref.SupervisorRef, createdAt string) (tasksubmit.SubmitRecord, error) {
	rec := tasksubmit.SubmitRecord{SchemaVersion: task.SchemaVersion, RootID: root, TaskID: id, SpecSHA256: specHash, MetaSHA256: metaHash, Label: Label(root, id), Supervisor: supervisor, CreatedAt: createdAt}
	if err := tasksubmit.ValidateSubmitRecord(&rec); err != nil {
		return tasksubmit.SubmitRecord{}, err
	}
	return rec, nil
}

func MatchReceipt(r *supervisorreceipt.SupervisorReceipt, submit *tasksubmit.SubmitRecord) error {
	if err := supervisorreceipt.ValidateSupervisorReceipt(r); err != nil {
		return err
	}
	if r.RootID != submit.RootID || r.TaskID != submit.TaskID || r.SpecSHA256 != submit.SpecSHA256 || r.MetaSHA256 != submit.MetaSHA256 || r.Label != submit.Label || r.SupervisorRef() != submit.Supervisor {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// SameReceipt compares the entire persisted receipt on a create-once collision.
func SameReceipt(existing, candidate *supervisorreceipt.SupervisorReceipt) bool {
	return reflect.DeepEqual(existing, candidate)
}
