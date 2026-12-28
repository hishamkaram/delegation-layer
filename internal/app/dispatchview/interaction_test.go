package dispatchview

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

func TestResultNamesTheModeOfTheTaskItReports(t *testing.T) {
	for _, tc := range []struct {
		name     string
		observed dispatchresult.DispatchResult
		want     interactionmode.Mode
	}{
		{"new task", dispatchresult.DispatchResult{InteractionMode: interactionmode.Ordinary, Creation: &taskcreation.CreationResult{}}, interactionmode.Ordinary},
		{"refused before creation", dispatchresult.DispatchResult{InteractionMode: interactionmode.Interactive, Failure: task.ErrEvidenceFault}, interactionmode.Interactive},
		{"mode never settled", dispatchresult.DispatchResult{Failure: task.ErrEvidenceFault}, ""},
		{"saved task", dispatchresult.DispatchResult{InteractionMode: interactionmode.Ordinary, Existing: &existingtask.ExistingTaskResult{InteractionMode: interactionmode.Interactive}}, interactionmode.Interactive},
		{"conflicting task", dispatchresult.DispatchResult{InteractionMode: interactionmode.Ordinary, Existing: &existingtask.ExistingTaskResult{Failure: task.ErrRequestConflict}}, ""},
		{"completed interrupted creation", dispatchresult.DispatchResult{InteractionMode: interactionmode.Interactive, Existing: &existingtask.ExistingTaskResult{Creation: &taskcreation.CreationResult{}}}, interactionmode.Interactive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := interactionMode(tc.observed); got != tc.want {
				t.Fatalf("mode = %q, want %q", got, tc.want)
			}
		})
	}
}
