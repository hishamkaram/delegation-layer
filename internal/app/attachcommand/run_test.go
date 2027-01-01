package attachcommand_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/turnfixture"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func attach(t *testing.T, root, id string, more ...string) (int, []record.Record) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := app.Run(append([]string{"attach", id, "--json", "--root", root}, more...), &stdout, &stderr, app.Dependencies{})
	if stderr.Len() != 0 {
		t.Fatalf("diagnostics: %s", stderr.String())
	}
	var records []record.Record
	for line := range strings.Lines(stdout.String()) {
		var sent record.Record
		if err := json.Unmarshal([]byte(line), &sent); err != nil || sent.SchemaVersion != record.SchemaVersion || sent.TaskID != id {
			t.Fatalf("line %q: %v", line, err)
		}
		records = append(records, sent)
	}
	return code, records
}

func publish(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	if outcome, cleanup, err := td.Collect(predicateref.FixturePredicateRef()); outcome == nil || errors.Join(cleanup, err) != nil {
		t.Fatalf("publication: %v %v", cleanup, err)
	}
}

func TestExitStatusFollowsTheEnd(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	code, records := attach(t, store.Root, td.TaskID)
	last := records[len(records)-1]
	if code != 3 || last.Error == nil || last.Error.Code != "collect_required" || last.Error.NextAction != "collect_task" || last.Cursor == "" {
		t.Fatalf("sealed task: exit %d, %+v", code, last.Error)
	}
	publish(t, td)
	code, records = attach(t, store.Root, td.TaskID, "--after", last.Cursor)
	if last = records[len(records)-1]; code != 0 || last.End == nil || last.End.Verdict != "committed" {
		t.Fatalf("committed task: exit %d, %+v", code, last)
	}

	store, td, _ = lifecyclefixture.NewAppTestTask(t, false)
	turnfixture.SealRejected(t, td)
	publish(t, td)
	code, records = attach(t, store.Root, td.TaskID)
	if last = records[len(records)-1]; code != 4 || last.End == nil || last.End.Verdict != "rejected" {
		t.Fatalf("rejected task: exit %d, %+v", code, last)
	}
}

func TestFailuresAreRecordsWithACodeAndANextAction(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	damaged, broken, _ := lifecyclefixture.NewAppTestTask(t, true)
	publish(t, broken)
	if err := os.WriteFile(filepath.Join(broken.Dir, "result.txt"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	kept, pruned, _ := lifecyclefixture.NewAppTestTask(t, false)
	retirementtest.CloseLifetime(t, pruned, lifetimerecord.LifetimeTerminationBudget)
	retirementtest.EnableRetention(t, kept)
	retirementtest.RetireClosed(t, kept, pruned.TaskID)
	partial, briefless, _ := lifecyclefixture.NewAppTestTask(t, true)
	if err := os.Remove(filepath.Join(briefless.Dir, "brief.md")); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		root, id string
		more     []string
		exit     int
		code     string
		next     string
	}{
		"unknown task":   {store.Root, strings.Repeat("0", 32), nil, 1, "task_not_found", "check_task_id"},
		"damaged cursor": {store.Root, td.TaskID, []string{"--after", "abc"}, 2, "invalid_cursor", ""},
		"changed result": {damaged.Root, broken.TaskID, nil, 1, "task_evidence_invalid", ""},
		"missing brief":  {partial.Root, briefless.TaskID, nil, 1, "task_evidence_invalid", ""},
		"pruned task":    {kept.Root, pruned.TaskID, nil, 1, "task_pruned", ""},
	} {
		t.Run(name, func(t *testing.T) {
			code, records := attach(t, test.root, test.id, test.more...)
			last := records[len(records)-1]
			if code != test.exit || last.Error == nil || last.Error.Code != test.code || last.Error.NextAction == "" || last.Error.Stage == "" || last.Error.Message == "" {
				t.Fatalf("exit %d, %+v", code, last.Error)
			}
			if test.next != "" && (last.Error.NextAction != test.next || last.Error.Message != "This state root has no task with ID "+test.id+". Check the task ID and --root.") {
				t.Fatalf("%+v", last.Error)
			}
		})
	}
}

// A lock file is opened only after the first records were sent.
func TestATaskThatLostARecordIsNotCalledMissing(t *testing.T) {
	for _, lock := range []string{".run.lock", ".admission.lock"} {
		t.Run(lock, func(t *testing.T) {
			store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
			publish(t, td)
			if err := os.Remove(filepath.Join(td.Dir, lock)); err != nil {
				t.Fatal(err)
			}
			code, records := attach(t, store.Root, td.TaskID)
			last := records[len(records)-1].Error
			if code != 1 || last == nil || last.Code != "task_evidence_invalid" || last.NextAction == "check_task_id" || !strings.Contains(last.Message, lock) {
				t.Fatalf("exit %d, %+v", code, last)
			}
		})
	}
}

type closedPipe struct{ writes int }

func (c *closedPipe) Write([]byte) (int, error) { c.writes++; return 0, os.ErrClosed }

func TestAReaderThatLeftEndsTheWatchAtTheNextRecord(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	publish(t, td)
	stdout := &closedPipe{}
	var stderr bytes.Buffer
	if code := app.Run([]string{"attach", td.TaskID, "--json", "--root", store.Root}, stdout, &stderr, app.Dependencies{}); code != 1 || stdout.writes != 1 {
		t.Fatalf("exit %d after %d writes", code, stdout.writes)
	}
}
