package continuationfailure_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priorresolution"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priortermination"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorbind"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
)

func TestContinuationFailureSourceBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		invoke func(*testing.T, teamfixture.Fixture) error
		reason string
		cause  error
	}{
		{name: "missing predecessor records", reason: "predecessor_records_unavailable", cause: os.ErrNotExist, invoke: func(_ *testing.T, f teamfixture.Fixture) error {
			_, _, err := successorbind.ContinuationOptionsForTask(f.Store, dispatchscope.DispatchOptions{}, strings.Repeat("9", 32))
			return err
		}},
		{name: "missing profile composition", reason: "continuation_profiles_unavailable", cause: task.ErrEvidenceFault, invoke: func(_ *testing.T, f teamfixture.Fixture) error {
			_, _, err := successorbind.ContinuationOptionsForTask(f.Store, dispatchscope.DispatchOptions{}, f.Request.TaskID)
			return err
		}},
		{name: "missing observed and recorded session", reason: "predecessor_session_unavailable", cause: os.ErrNotExist, invoke: func(t *testing.T, f teamfixture.Fixture) error {
			_, err := priorresolution.ResolvePredecessorContext(t.Context(), f.Store, priorresolution.PredecessorOptions{}, *f.Request, f.Request.TaskID)
			return err
		}},
		{name: "canceled predecessor observation", reason: "predecessor_observation_failed", cause: context.Canceled, invoke: func(t *testing.T, f teamfixture.Fixture) error {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return priortermination.PredecessorTerminatedContext(ctx, f.Store.Root, f.TaskDir, f.Request, superroute.SupervisorOptions{})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := teamfixture.New(t)
			before, err := fixture.Store.TaskIDs(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			failure := tc.invoke(t, fixture)
			if continuationfailure.ReasonOf(failure) != continuationfailure.Reason(tc.reason) || !errors.Is(failure, tc.cause) {
				t.Fatalf("failure = %v reason %q, want %q with original cause %v", failure, continuationfailure.ReasonOf(failure), tc.reason, tc.cause)
			}
			after, err := fixture.Store.TaskIDs(t.Context())
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("refusal created a successor: %v -> %v (%v)", before, after, err)
			}
		})
	}
}
