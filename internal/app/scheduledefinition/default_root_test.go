package scheduledefinition_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"
)

func TestScheduleDefaultIsSharedAcrossWorkingDirectoriesAndIgnoresAmbientRoot(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("HOME", profile)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(profile, "config"))
	invented := filepath.Join(t.TempDir(), "invented")
	t.Setenv("DELEGATE_ROOT", invented)
	args := schedulefixture.CreateArgs(t)
	t.Chdir(args.Cwd)
	var stdout, stderr bytes.Buffer
	// Drop the helper's explicit root to exercise ordinary public CLI resolution.
	code := app.Run(schedulefixture.CreateArgv(args)[2:], &stdout, &stderr, app.Dependencies{})
	var created controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	assertScheduleStartRequired(t, code, created)
	t.Chdir(t.TempDir())
	stdout.Reset()
	stderr.Reset()
	code = app.Run([]string{"schedule", "list", "--json"}, &stdout, &stderr, app.Dependencies{})
	var listed controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if code != 0 || listed.RootID != created.RootID || listed.Schedules == nil || len(*listed.Schedules) != 1 || (*listed.Schedules)[0].ID != schedulefixture.ID {
		t.Fatalf("cwd changed the default store: code=%d response=%+v", code, listed)
	}
	if _, err := os.Lstat(invented); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ambient DELEGATE_ROOT selected state: %v", err)
	}
}
