package dispatch_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func TestWorkbenchDispatchRejectsInvalidRequestWithoutCreatingRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	w := app.NewWorkbench(app.Dependencies{Environment: []string{}})
	a := app.Arguments{Values: commandinput.Values{Root: root, Provider: "codex:exec", BriefBytes: []byte("brief"), Cwd: t.TempDir()}}
	a.Config.Permission = "invalid"
	result := w.Dispatch(t.Context(), a)
	// Permission validation remains at the shared request boundary.
	if result.Code != 2 || result.Err == nil || result.Response.TaskRecord == "created" {
		t.Fatalf("invalid dispatch = %+v", result)
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("validation created root: %v", err)
	}
}
