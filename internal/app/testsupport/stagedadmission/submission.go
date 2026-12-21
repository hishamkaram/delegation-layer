package stagedadmission

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasksubmitcommit "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitcommit"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
)

// New creates an unadmitted ordinary task whose immutable
// supervisor binding is the fixture's published private supervisor.
func New(t *testing.T, store *taskdir.Store, binding supervisorref.SupervisorRef) (*taskdir.TaskDir, *metarecord.MetaRecord) {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("staged submission during blocked custody")
	request := historicaltask.Record(store.RootID, workspace, brief)
	profile := fixtureturn.ExecutionProfile(&request, "/usr/bin/true", nil)
	meta := tasktaskmeta.NewMeta(request, profile, binding, "/usr/bin/true", metarecord.RunnerOwnershipCustom, "app-test")
	td, err := store.CreateTask(request.TaskID, &request, brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	_, persisted, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	return td, persisted
}

// Require submits through the canonical staged path and
// requires the matched admission, its durable receipt and the enqueue
// dispatch. The fixture transport answers add with row 9 and accepts enqueue;
// no real queue schedules or launches anything.
func Require(td *taskdir.TaskDir, meta *metarecord.MetaRecord, supervisor *pueue.Client, enqueues *atomic.Int32) error {
	reservation, err := td.ReserveSubmissionContext(context.Background(), meta.SupervisorConfig)
	if err != nil {
		return err
	}
	result := tasksubmitcommit.SubmitWithClient(td, nil, meta, supervisor, "/usr/bin/true", reservation)
	if err = errors.Join(result.Failure, reservation.Release()); err != nil {
		return err
	}
	if result.Admission != task.AdmissionAdmitted || result.Pending != "" {
		return fmt.Errorf("staged submission admission=%s pending=%q", result.Admission, result.Pending)
	}
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		return err
	}
	if receipt.NumericTaskID != 9 || !supervisorref.SameSupervisorIdentity(receipt.SupervisorRef(), supervisor.Binding()) {
		return fmt.Errorf("staged receipt = %+v", receipt)
	}
	if dispatched := enqueues.Load(); dispatched != 1 {
		return fmt.Errorf("staged submission dispatched %d enqueues, want 1", dispatched)
	}
	return nil
}
