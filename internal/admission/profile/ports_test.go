package profile

import (
	"context"
	"errors"
	"testing"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type failedProfileSource struct {
	fault        error
	historical   bool
	currentCalls int
	taskCalls    int
}

func (source *failedProfileSource) Current(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
	source.currentCalls++
	return providercandidate.ProfileCandidate{}, source.fault
}

func (source *failedProfileSource) ForTask(taskspec.TaskRecord, *taskmeta.MetaRecord, []string) (providercandidate.ProfileCandidate, bool, error) {
	source.taskCalls++
	return providercandidate.ProfileCandidate{}, source.historical, source.fault
}

func TestProfileFactoryFailureDoesNotFallbackOrReadEvidence(t *testing.T) {
	fault := errors.New("selected factory failed")
	for _, historical := range []bool{false, true} {
		for _, worker := range []bool{false, true} {
			source := &failedProfileSource{fault: fault, historical: historical}
			profiles := NewProfiles(source, func(context.Context, string) (*taskdir.Store, error) {
				t.Fatal("factory failure reached evidence reader")
				return nil, task.ErrEvidenceFault
			}, []string{})
			var err error
			if worker {
				_, err = profiles.ForWorker("", taskspec.TaskRecord{}, nil)
			} else {
				_, _, err = profiles.ExistingContext(t.Context(), "", taskspec.TaskRecord{}, taskmeta.MetaRecord{})
			}
			if !errors.Is(err, fault) || source.taskCalls != 1 || source.currentCalls != 0 {
				t.Fatalf("historical=%t worker=%t: err=%v task calls=%d current calls=%d", historical, worker, err, source.taskCalls, source.currentCalls)
			}
		}
	}
}
