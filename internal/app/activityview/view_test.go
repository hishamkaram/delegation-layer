package activityview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestHumanLineNamesOnlyWhatIsKnown(t *testing.T) {
	for want, state := range map[string]*activity.State{
		"":                         nil,
		"activity state=working\n": {Name: activity.Working},
		"activity state=working detail=\"command: ls \\\"a b\\\"\"\n":                     {Name: activity.Working, Detail: `command: ls "a b"`},
		"activity state=unknown reason=runner_gone last_output_at=2026-01-02T03:04:05Z\n": {Name: activity.Unknown, Reason: activity.RunnerGone, LastOutputAt: "2026-01-02T03:04:05Z"},
	} {
		var output strings.Builder
		WriteHuman(&output, state)
		if output.String() != want {
			t.Errorf("human line = %q, want %q", output.String(), want)
		}
	}
}

// The state is secondary to status, so a failed read must reach the caller's
// diagnostics instead of disappearing behind "unknown".
func TestFailedReadIsReportedBesideAnUnknownState(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	if err := os.WriteFile(filepath.Join(td.Dir, "provider.exit"), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	var reports []error
	state := Observe(t.Context(), reader, td.TaskID, func(err error) { reports = append(reports, err) })
	if state == nil || state.Name != activity.Unknown || state.Reason != activity.RecordsUnreadable || len(reports) != 1 {
		t.Fatalf("damaged task = %+v with reports %v; want unknown and one report", state, reports)
	}
}
