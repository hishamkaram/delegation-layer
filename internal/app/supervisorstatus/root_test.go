package supervisorstatus_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	rootfixture "github.com/hishamkaram/delegation-layer/internal/app/supervisorroot/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestSupervisorStatusDoesNotInitializeState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"supervisor", "status", "--root", root, "--json"}, &stdout, &stderr, app.Dependencies{})
	if code != 0 {
		t.Fatalf("supervisor status exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Command != "supervisor" || response.SupervisorControl == nil ||
		response.SupervisorControl.Action != "status" ||
		response.SupervisorControl.State != "not_initialized" ||
		response.SupervisorControl.LegacyReachability != "not_present" ||
		response.SupervisorControl.ActiveWork != "none" ||
		response.SupervisorControl.NextAction != "none" || response.Error != "" {
		t.Fatalf("unexpected supervisor status response: %+v", response)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only supervisor status initialized state root: %v", err)
	}
}

func TestSupervisorStatusTreatsStoreWithoutPrivateConfigAsNotInitialized(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before := rootfixture.Snapshot(t, root)

	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"supervisor", "status", "--root", root, "--json"}, &stdout, &stderr, app.Dependencies{})
	if code != 0 {
		t.Fatalf("supervisor status exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	control := response.SupervisorControl
	if control == nil || control.State != "not_initialized" || control.LegacyReachability != "not_present" || control.ActiveWork != "none" || control.NextAction != "none" {
		t.Fatalf("store without private config was not treated as uninitialized: %+v", control)
	}
	rootfixture.RequireUnchanged(t, root, before)
}

func TestSupervisorStatusRejectsDamagedStateRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("damaged-root fixture permissions=%#o, want 0700", info.Mode().Perm())
	}
	before := rootfixture.Snapshot(t, root)
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"supervisor", "status", "--root", root, "--json"}, &stdout, &stderr, app.Dependencies{})
	if code != 1 {
		t.Fatalf("damaged state root permissions=%#o exit=%d, want 1: stdout=%q stderr=%q", info.Mode().Perm(), code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	rootfixture.RequireUnavailable(t, response, "status")
	rootfixture.RequireUnchanged(t, root, before)
}
