package continuation

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/formfixture"
)

func TestTaskContinuationDoesNotBroadenPermissionOrLoseSuccessorIdentity(t *testing.T) {
	base := app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}
	id := strings.Repeat("a", 32)
	action := New(nil, base, id)
	for _, field := range action.Fields {
		if field.Label == "Permission" || field.Label == "Provider" || field.Label == "Working directory" {
			t.Fatalf("continuation offers an unsupported override: %s", field.Label)
		}
	}
	a := formfixture.Prepare(t, action, map[string]string{"Budget": "20m"})
	if a.TaskID != id || a.SuccessorTaskID == id || a.Config.Permission != "" {
		t.Fatalf("continuation changed inherited authority: %+v", a)
	}
	// The form has no mode field, so the predecessor's mode is kept.
	if !a.InteractionOmitted {
		t.Fatal("continuation chose a mode the form never showed")
	}
	if err := recordid.ValidateTaskID(a.SuccessorTaskID); err != nil {
		t.Fatal(err)
	}
	if action.Reconciliation(a)[4] != a.SuccessorTaskID {
		t.Fatal("successor reconciliation targets the predecessor")
	}
}

func TestContinuationFormReachesCanonicalPredecessorLookup(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	root := store.Root
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	backend := app.NewWorkbench(app.Dependencies{Environment: []string{}})
	base := app.Arguments{Values: commandinput.Values{Root: root}}
	for _, preset := range []string{"", strings.Repeat("a", 32)} {
		action := New(backend, base, preset)
		request := formfixture.Prepare(t, action, map[string]string{"Predecessor task": strings.Repeat("b", 32), "Budget": "1m"})
		result := backend.Continue(t.Context(), request)
		if request.TaskID != strings.Repeat("b", 32) || result.Code != 1 || !errors.Is(result.Err, os.ErrNotExist) {
			t.Fatalf("form failed before canonical predecessor lookup: %+v", result)
		}
	}
}
