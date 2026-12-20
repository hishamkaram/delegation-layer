package connectorrequest_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestConnectorExistingTaskSpecGuardsRejectBeforeEffects(t *testing.T) {
	for _, command := range []string{"status", "collect", "cancel", "result"} {
		t.Run(command, func(t *testing.T) {
			fixture := connectorfixture.Open(t)
			args := []string{command, fixture.Request.TaskID}
			if command == "cancel" {
				args = append(args, "--id", strings.Repeat("f", 32))
			}
			if command == "result" {
				args = []string{"result", "read", fixture.Request.TaskID, "--expected-descriptor", filepath.Join(t.TempDir(), "must-not-read.json")}
			}
			args = append(args, "--expected-spec-sha256", strings.Repeat("b", 64))
			response, code := fixture.Public(t, invoke, args...)
			if code != 1 || response.Outcome != nil {
				t.Fatalf("wrong existing spec was not rejected before work: code%d response%+v", code, response)
			}
			assertConnectorWrongSpecNoEffects(t, fixture, response)
		})
	}
}

func assertConnectorWrongSpecNoEffects(t *testing.T, fixture *connectorfixture.State, response controlresponse.Envelope) {
	t.Helper()
	if !strings.Contains(response.Error, task.ErrRequestConflict.Error()) {
		t.Fatalf("wrong spec reached another operation instead of its canonical guard: %s", response.Error)
	}
	if response.Connector != nil && (response.Connector.ResultRange != nil || response.Connector.ExecutionClosure != nil) {
		t.Fatal("wrong spec returned result bytes or release proof")
	}
	stops, err := fixture.Task.ReadStopRecords()
	if err != nil || len(stops) != 0 {
		t.Fatalf("wrong spec created cancellation: %+v %v", stops, err)
	}
	if _, err = fixture.Task.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrong spec submitted work: %v", err)
	}
	if _, err = os.Lstat(filepath.Join(fixture.Task.Dir, "outcome.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrong spec published outcome: %v", err)
	}
}

func TestConnectorPublicKnownSpecStatusMatchesCanonicalReceipt(t *testing.T) {
	fixture := connectorfixture.Open(t)
	data, err := os.ReadFile(filepath.Join(fixture.Task.Dir, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	spec := taskdigest.ComputeSHA256(data)
	response, code := fixture.Public(t, invoke, "status", fixture.Request.TaskID, "--expected-spec-sha256", spec)
	if code != 0 || response.Connector == nil || response.Connector.Receipt == nil || response.Connector.Receipt.SpecSHA256 != spec {
		t.Fatalf("matching known-spec status failed: code%d response%+v", code, response)
	}
}

func TestConnectorFenceRejectsWrongSpecBeforeEffects(t *testing.T) {
	for _, name := range []string{"complete", "partial"} {
		t.Run(name, func(t *testing.T) {
			f := connectorfixture.Open(t)
			if name == "partial" {
				if err := os.Remove(filepath.Join(f.Task.Dir, "meta.json")); err != nil {
					t.Fatal(err)
				}
			}
			response, code := f.Public(t, invoke, "resolve", f.Request.TaskID, "--fence-if-absent", "--expected-spec-sha256", strings.Repeat("b", 64))
			if code == 0 || !strings.Contains(response.Error, task.ErrRequestConflict.Error()) {
				t.Fatalf("wrong spec controlled task: %+v code=%d", response, code)
			}
			refusal, err := f.Store.ReadNamespaceRefusalContext(t.Context(), f.Request.TaskID)
			if err != nil || refusal != nil {
				t.Fatalf("wrong spec persisted refusal: %+v err=%v", refusal, err)
			}
		})
	}
}
