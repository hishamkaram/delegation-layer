package controlfixture

import (
	"errors"
	"testing"

	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func CommitRoutedTaskSubmission(t *testing.T, td *taskdir.TaskDir, binding supervisorref.SupervisorRef) *tasksubmit.SubmitRecord {
	t.Helper()
	permit, err := td.PrepareSubmission(binding)
	if permit != nil {
		t.Cleanup(func() {
			if closeErr := permit.Release(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	submission, err := td.ReadSubmission()
	if err != nil {
		t.Fatal(err)
	}
	return submission
}
