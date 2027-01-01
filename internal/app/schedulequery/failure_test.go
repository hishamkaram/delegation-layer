package schedulequery_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestScheduleQueriesDoNotInitializeMissingStores(t *testing.T) {
	for _, initialized := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing_root", true: "missing_database"}[initialized], func(t *testing.T) {
			assertScheduleQueriesDoNotInitializeMissingStore(t, initialized)
		})
	}
}

func assertScheduleQueriesDoNotInitializeMissingStore(t *testing.T, initialized bool) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	if initialized {
		store, err := taskdir.InitStore(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range []string{"history", "execution"} {
		response, code, _ := schedulefixture.Run(t, app.Run, root, action, schedulefixture.ID)
		if code != 1 || response.ScheduleQueryError == nil || response.ScheduleQueryError.Code != "not_found" || response.Error == "" {
			t.Fatalf("%s: code=%d response=%+v", action, code, response)
		}
		if response.ScheduleHistory != nil && response.ScheduleHistory.Entries != nil {
			t.Fatal("missing storage was reported as a successful empty history")
		}
	}
	if _, err := os.Lstat(filepath.Join(root, ".scheduler")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read initialized scheduler storage: %v", err)
	}
	if !initialized {
		if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("read initialized missing root: %v", err)
		}
	}
}

func TestScheduleQueryMissingRowsAreNotEmptySuccess(t *testing.T) {
	root, _, _ := schedulefixture.New(t)
	id := strings.Repeat("f", 32)
	for _, action := range []string{"history", "execution"} {
		response, code, _ := schedulefixture.Run(t, app.Run, root, action, id)
		if code != 1 || response.ScheduleQueryError == nil || response.ScheduleQueryError.Code != "not_found" {
			t.Fatalf("missing %s row: code=%d response=%+v", action, code, response)
		}
		if !strings.Contains(response.Error, id) || !strings.Contains(response.Error, "delegate schedule list") {
			t.Fatalf("%s error %q does not name the schedule and how to find one", action, response.Error)
		}
		if response.ScheduleHistory != nil && response.ScheduleHistory.Entries != nil {
			t.Fatal("missing schedule was reported as an empty page")
		}
	}
}

func TestScheduleQueriesInvalidInputPrecedesOpeningRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	for _, argv := range [][]string{
		{"history", schedulefixture.ID, "--limit", "0"},
		{"history", schedulefixture.ID, "--limit", "101"},
		{"history", schedulefixture.ID, "--before", "2026-10-31"},
		{"execution", "invalid"},
	} {
		var stdout, stderr bytes.Buffer
		args := append([]string{"--root", root, "schedule"}, argv...)
		code := app.Run(append(args, "--json"), &stdout, &stderr, app.Dependencies{})
		if code != 2 {
			t.Errorf("argv=%v code=%d stdout=%s stderr=%s", argv, code, stdout.String(), stderr.String())
		}
	}
	if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("invalid query initialized root: %v", err)
	}
}

func TestScheduleExecutionRetainsOccurrenceOnIdentityFault(t *testing.T) {
	state, td, _, occurrence := schedulefixture.Execution(t, true)
	path := filepath.Join(td.Dir, "provider.started.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var started startedrecord.ProviderStartedRecord
	if err = json.Unmarshal(contents, &started); err != nil {
		t.Fatal(err)
	}
	started.TaskID = strings.Repeat("d", 32)
	data, err := json.Marshal(started)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, path, data)
	response, code, _ := schedulefixture.Run(t, app.Run, state.Root, "execution", td.TaskID)
	execution := schedulefixture.RequireFault(t, response, code, "identity_mismatch")
	if execution.Occurrence.TaskID != td.TaskID || !execution.Occurrence.Due.Equal(occurrence.Due) || execution.Occurrence.Observation.Provenance != "unobserved" {
		t.Fatalf("failed inspection erased known occurrence or exposed invalid evidence: %+v", execution)
	}
}

func TestScheduleExecutionResponseNeverTruncatesDescriptors(t *testing.T) {
	response := controlresponse.New("schedule")
	payload := taskpayload.PayloadDescriptor{Basename: "result.txt", Length: 42, SHA256: strings.Repeat("a", 64)}
	raw := logdescriptor.LogDescriptor{Path: strings.Repeat("x", commandoutput.MaxJSONResponseBytes), Available: true}
	response.ScheduleExecution = &scheduleview.ExecutionResponse{Complete: true, NextAction: "none", LocalEvidence: &scheduleview.ExecutionEvidenceResponse{Payload: &payload, Raw: []logdescriptor.LogDescriptor{raw}}}
	var output bytes.Buffer
	if err := responsejson.Write(&output, response); !errors.Is(err, commandoutput.ErrJSONResponseTooLarge) || output.Len() != 0 {
		t.Fatalf("oversize descriptors were emitted or truncated: len=%d err=%v", output.Len(), err)
	}
	if *response.ScheduleExecution.LocalEvidence.Payload != payload || response.ScheduleExecution.LocalEvidence.Raw[0].Path != raw.Path {
		t.Fatal("presentation mutated authoritative descriptors")
	}
	if err := responsehuman.Write(&output, response); !errors.Is(err, commandoutput.ErrJSONResponseTooLarge) || output.Len() != 0 {
		t.Fatalf("oversize human output was emitted: len=%d err=%v", output.Len(), err)
	}
}
