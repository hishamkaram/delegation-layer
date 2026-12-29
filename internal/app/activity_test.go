package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrunner"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

// The status command and the task list are two views of the same task folder.
// Whatever its records say, both must show the same state.
func TestStatusAndTaskListShowTheSameState(t *testing.T) {
	idle := Dependencies{ResourceChecker: resourcecheck.Clear()}
	for name, tc := range map[string]struct {
		prepare func(t *testing.T) (root, id string, deps Dependencies)
		want    activity.State
	}{
		"not submitted": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Unknown, Reason: activity.NotSubmitted},
		},
		"open question": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, _ := newAppInteractiveTask(t)
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.WaitingForYou},
		},
		"lost runner": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, permit := newAppInteractiveTask(t)
				if err := permit.Release(); err != nil {
					t.Fatal(err)
				}
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Unknown, Reason: activity.RunnerGone},
		},
		"sealed": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Finishing},
		},
		"finished": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td := finishedAppTask(t)
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Ended},
		},
		"finished beside a damaged lifetime record": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td := finishedAppTask(t)
				if err := os.MkdirAll(filepath.Join(td.Dir, "lifetime"), 0o700); err != nil {
					t.Fatal(err)
				}
				testfile.Write(t, filepath.Join(td.Dir, "lifetime", "worker-wait.json"), []byte("damaged"))
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Ended},
		},
		"damaged seal": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
				testfile.Write(t, filepath.Join(td.Dir, "provider.exit"), []byte("damaged"))
				return store.Root, td.TaskID, idle
			},
			want: activity.State{Name: activity.Unknown, Reason: activity.RecordsUnreadable},
		},
		"interrupted by a restart": {
			prepare: func(t *testing.T) (string, string, Dependencies) {
				fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
				return fixture.root, fixture.req.TaskID, rebootDependencies(t, fixture)
			},
			want: activity.State{Name: activity.Ended, Reason: activity.Interrupted},
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, id, deps := tc.prepare(t)
			shown := status(Arguments{Values: commandinput.Values{Root: root, TaskID: id}}, deps).response.Activity
			listed := taskListState(t, root, id)
			if shown == nil || listed == nil || *shown != *listed {
				t.Fatalf("status shows %+v, the task list shows %+v", shown, listed)
			}
			got := *shown
			got.LastOutputAt = ""
			if got != tc.want {
				t.Fatalf("state = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func taskListState(t *testing.T, root, id string) (state *activity.State) {
	t.Helper()
	home := t.TempDir()
	catalog, err := history.Open(t.Context(), history.Options{Root: root, Environment: []string{"HOME=" + home, "XDG_CACHE_HOME=" + filepath.Join(home, "cache")}, Registry: predicate.Default()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := catalog.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	results, err := catalog.ObserveBatch(t.Context(), []history.Identity{{Kind: indexrecord.IndexLocal, TaskID: id}})
	if err != nil {
		t.Fatal(err)
	}
	return results[0].Activity
}

func finishedAppTask(t *testing.T) (*taskdir.Store, *taskdir.TaskDir) {
	t.Helper()
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	outcome, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
	if outcome == nil || errors.Join(cleanup, err) != nil {
		t.Fatalf("fixture publication: %v %v", cleanup, err)
	}
	return store, td
}
