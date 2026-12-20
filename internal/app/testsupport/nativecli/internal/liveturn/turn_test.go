package liveturn

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

type admissionHost struct {
	Host
	id string
}

func (h admissionHost) RootID() string { return h.id }
func TestRuntimeRestartLiveCodexAdmissionRequiresBoundSubject(t *testing.T) {
	id := strings.Repeat("a", 32)
	if err := recordid.ValidateTaskID(id); err != nil {
		t.Fatal(err)
	}
	rootID, err := randomid.NewRootID()
	if err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"created", "not created", "foreign root", "foreign task", "omitted task", "wrong command", "wrong schema"} {
		t.Run(variant, func(t *testing.T) {
			live := Turn{fixture: admissionHost{id: rootID}, taskID: id, state: runtimeRestartLiveCodexUncertain}
			response := controlresponse.Envelope{SchemaVersion: 1, Command: "dispatch", RootID: rootID, TaskID: id, TaskRecord: "not_created"}
			want := runtimeRestartLiveCodexUncertain
			switch variant {
			case "created":
				response.TaskRecord, want = "created", runtimeRestartLiveCodexCreated
			case "not created":
				want = runtimeRestartLiveCodexNotCreated
			case "foreign root":
				response.RootID = "other-root"
			case "foreign task":
				response.TaskID = strings.Repeat("b", 32)
			case "omitted task":
				response.TaskID = ""
			case "wrong command":
				response.Command = "status"
			case "wrong schema":
				response.SchemaVersion = 2
			default:
				t.Fatal("unknown admission fixture")
			}
			live.recordAdmission(response)
			if live.state != want {
				t.Fatalf("admission state=%d want=%d", live.state, want)
			}
		})
	}
}

func TestRuntimeRestartLiveCodexQuiescenceRequiresClosedTask(t *testing.T) {
	for _, state := range []runtimeRestartLiveCodexState{runtimeRestartLiveCodexUnattempted, runtimeRestartLiveCodexUncertain, runtimeRestartLiveCodexNotCreated, runtimeRestartLiveCodexCreated} {
		live := Turn{state: state}
		if err := live.observeRuntimeQuiescence(t.Context()); !errors.Is(err, task.ErrInvalidPermit) {
			t.Fatalf("unclosed/unknown task gained runtime observation authority: state=%d err=%v", state, err)
		}
	}
}

func TestRuntimeRestartLiveCodexQuiescenceCleanupBlocksRootDeletion(t *testing.T) {
	unresolved := errors.New("fixture runtime observation cleanup is unresolved")
	live := Turn{state: runtimeRestartLiveCodexClosed, observationCleanupErr: unresolved}
	if err := live.Close(t, t.Context()); !errors.Is(err, unresolved) {
		t.Fatalf("closed task hid an owned runtime observation cleanup failure: %v", err)
	}
}

func TestRuntimeRestartLiveCodexEvidenceRequiresAbsoluteDirectory(t *testing.T) {
	scratch := t.TempDir()
	// Even a counterexample without the directory guard can write only inside
	// this owned scratch tree; no failed test can leave diagnostics in the repo.
	t.Chdir(scratch)
	relative := filepath.Join("relative", "evidence")
	if err := os.MkdirAll(relative, 0o700); err != nil {
		t.Fatal(err)
	}
	expired := filepath.Join(scratch, "expired")
	if err := os.Mkdir(expired, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(expired); err != nil {
		t.Fatal(err)
	}
	data := []byte("{\"fixture\":true}\n")
	for _, directory := range []string{"", relative, expired} {
		live := Turn{evidenceDir: directory}
		if err := live.writeEvidence("probe", data); err == nil {
			t.Errorf("unavailable evidence directory %q accepted a diagnostic write", directory)
		}
		if _, err := os.Lstat(filepath.Join(directory, "probe.json")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("refused evidence location %q retained an unexpected file: %v", directory, err)
		}
	}
	owned := filepath.Join(scratch, "owned")
	if err := os.Mkdir(owned, 0o700); err != nil {
		t.Fatal(err)
	}
	live := Turn{evidenceDir: owned}
	if err := live.writeEvidence("probe", data); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(owned, "probe.json")); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("owned evidence directory did not retain the exact diagnostic: %v", err)
	}
}
