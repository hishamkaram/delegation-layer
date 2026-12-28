package prepared_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func recordedTeamTask(t *testing.T) (*taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	store := storefixture.Open(t, taskdir.InitStore)
	request, meta, brief := taskfixture.Input(t, store.RootID)
	request.Team = &taskteam.TeamContext{
		SchemaVersion: 1, TeamRevision: 3, TeamName: "Review team", TeamPurpose: "Review changes.", MemberName: "Primary",
		Target: taskteam.TeamTarget{
			Team:     taskteam.TeamReference{Scope: "project", TeamID: "review-team", Project: &taskteam.TeamProject{Kind: "directory", Path: request.CanonicalCwd}},
			MemberID: "primary", CatalogID: "0123456789abcdef0123456789abcdef",
		},
		Roles:  []taskteam.TeamRoleContext{{ID: "reviewer", Name: "Reviewer", Responsibility: "Check correctness."}},
		Intent: taskteam.TeamIntent{Config: taskrequest.TaskConfig{ReviewTarget: &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase, Value: "main"}}},
	}
	td, err := store.CreateTask(request.TaskID, request, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	return td, request
}

func TestRecordedRequestReadsImmutableFragmentWithoutMeta(t *testing.T) {
	td, want := recordedTeamTask(t)
	path := filepath.Join(td.Dir, "task.json")
	before := testfiles.Read(t, path)
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
	got, err := td.RecordedRequest()
	testassert.Must(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("recorded fragment = %+v, want %+v", got, want)
	}
	got.Team.Target.Team.Project.Path = filepath.Join(want.CanonicalCwd, "other")
	got.Team.Roles[0].Responsibility = "Changed caller value."
	got.Team.Intent.Config.ReviewTarget.Value = "other-branch"
	again, err := td.RecordedRequest()
	testassert.Must(t, err)
	if !reflect.DeepEqual(again, want) || !bytes.Equal(testfiles.Read(t, path), before) {
		t.Fatal("caller mutation changed recorded immutable request")
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "meta.json"))
	requireRecordedReadCannotLaunch(t, td)
}

func requireRecordedReadCannotLaunch(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	if _, _, err := td.PreparedRecords(); err == nil {
		t.Error("fragment read granted complete prepared-set validity")
	}
	start, startErr := td.PrepareStart(0)
	if start != nil {
		testassert.Must(t, start.Release())
		t.Error("fragment read granted a start permit")
	}
	if startErr == nil {
		t.Error("incomplete prepared set accepted by PrepareStart")
	}
	submit, submitErr := td.PrepareSubmission(supervisorref.SupervisorRef{})
	if submit != nil {
		testassert.Must(t, submit.Release())
		t.Error("fragment read granted a submission permit")
	}
	if submitErr == nil {
		t.Error("incomplete prepared set accepted by PrepareSubmission")
	}
	for _, name := range []string{"submit.json", "provider.start"} {
		testfiles.RequireAbsent(t, filepath.Join(td.Dir, name))
	}
}

func TestRecordedRequestDoesNotValidateOtherPreparedFragments(t *testing.T) {
	cases := []struct {
		name string
		edit func(*testing.T, *taskdir.TaskDir)
	}{
		{"missing brief", func(t *testing.T, td *taskdir.TaskDir) {
			testassert.Must(t, os.Remove(filepath.Join(td.Dir, "brief.md")))
		}},
		{"changed brief", func(t *testing.T, td *taskdir.TaskDir) {
			testfiles.Write(t, filepath.Join(td.Dir, "brief.md"), []byte("changed"))
		}},
		{"invalid metadata", func(t *testing.T, td *taskdir.TaskDir) {
			testfiles.Write(t, filepath.Join(td.Dir, "meta.json"), []byte(`{}`))
		}},
		{"invalid submission guard", func(t *testing.T, td *taskdir.TaskDir) {
			testfiles.Write(t, filepath.Join(td.Dir, "submit.json"), []byte(`{}`))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			td, want := recordedTeamTask(t)
			tc.edit(t, td)
			got, err := td.RecordedRequest()
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("unrelated fragment prevented request read: %+v, %v", got, err)
			}
			if _, _, err := td.PreparedRecords(); err == nil {
				t.Fatal("request-only validity granted prepared-set authority")
			}
		})
	}
}

func TestRecordedRequestRejectsInvalidIdentityAndTeam(t *testing.T) {
	cases := []struct {
		name string
		edit func(*taskspec.TaskRecord)
		want error
	}{
		{"root mismatch", func(r *taskspec.TaskRecord) { r.RootID = strings.Repeat("a", 32) }, taskfault.ErrIdentityMismatch},
		{"task mismatch", func(r *taskspec.TaskRecord) { r.TaskID = strings.Repeat("a", 32) }, taskfault.ErrIdentityMismatch},
		{"unsupported schema", func(r *taskspec.TaskRecord) { r.SchemaVersion++ }, taskfault.ErrUnsupportedSchema},
		{"invalid Team revision", func(r *taskspec.TaskRecord) { r.Team.TeamRevision = 0 }, taskteam.ErrInvalidTeamSelection},
		{"invalid Team catalog", func(r *taskspec.TaskRecord) { r.Team.Target.CatalogID = "" }, taskteam.ErrInvalidTeamSelection},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			td, request := recordedTeamTask(t)
			tc.edit(request)
			data, err := controlrecord.MarshalCanonical(request)
			testassert.Must(t, err)
			testfiles.Write(t, filepath.Join(td.Dir, "task.json"), data)
			got, err := td.RecordedRequest()
			if got != nil || !errors.Is(err, tc.want) {
				t.Fatalf("RecordedRequest = %+v, %v; want no record and %v", got, err, tc.want)
			}
		})
	}
}

func TestRecordedRequestRetainsStrictReadBoundary(t *testing.T) {
	for _, data := range [][]byte{[]byte(`{}`), []byte(`{"schema_version":1,"schema_version":1}`), []byte(`null`), bytes.Repeat([]byte(" "), controlrecord.MaxControlRecordSize+1)} {
		td, _ := recordedTeamTask(t)
		testfiles.Write(t, filepath.Join(td.Dir, "task.json"), data)
		if record, err := td.RecordedRequest(); err == nil || record != nil {
			t.Errorf("invalid request bytes accepted: %+v, %v", record, err)
		}
	}
	t.Run("missing request", func(t *testing.T) {
		td, _ := recordedTeamTask(t)
		testassert.Must(t, os.Remove(filepath.Join(td.Dir, "task.json")))
		if record, err := td.RecordedRequest(); record != nil || !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing request = %+v, %v; want absence", record, err)
		}
	})
	t.Run("unsafe request permissions", func(t *testing.T) {
		td, _ := recordedTeamTask(t)
		testassert.Must(t, os.Chmod(filepath.Join(td.Dir, "task.json"), 0o644))
		if record, err := td.RecordedRequest(); record != nil || !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("unsafe request = %+v, %v; want evidence fault", record, err)
		}
	})
}

// Any part of the prepared set is a legal interruption until submission or
// launch begins, but creation makes both locks before the first record.
func TestSavedRequestSeparatesInterruptedCreationFromDamage(t *testing.T) {
	for _, test := range []struct {
		name    string
		missing []string
		guard   string
		saved   bool
		failure error
	}{
		{name: "complete", saved: true},
		{name: "no metadata", missing: []string{"meta.json"}, saved: true},
		{name: "metadata only", missing: []string{"brief.md", "task.json"}},
		{name: "no records", missing: []string{"brief.md", "task.json", "meta.json"}},
		{name: "submitted without a request", missing: []string{"task.json"}, guard: "submit.json", failure: task.ErrInvariantFault},
		{name: "launched without a request", missing: []string{"task.json"}, guard: "provider.start", failure: task.ErrInvariantFault},
		{name: "no lock and no records", missing: []string{".admission.lock", ".run.lock", "brief.md", "task.json", "meta.json"}},
		{name: "one lock and no records", missing: []string{".run.lock", "brief.md", "task.json", "meta.json"}},
		{name: "records without the admission lock", missing: []string{".admission.lock"}, failure: task.ErrEvidenceFault},
		{name: "records without the run lock", missing: []string{".run.lock"}, failure: task.ErrEvidenceFault},
		{name: "only a guard without locks", missing: []string{".admission.lock", ".run.lock", "brief.md", "task.json", "meta.json"}, guard: "submit.json", failure: task.ErrEvidenceFault},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, td, want := savedRequestTask(t)
			for _, name := range test.missing {
				testassert.Must(t, os.Remove(filepath.Join(td.Dir, name)))
			}
			if test.guard != "" {
				testfiles.Write(t, filepath.Join(td.Dir, test.guard), []byte("{}"))
			}
			got, exists, err := store.SavedRequest(td.TaskID)
			if exists != (test.saved || test.failure != nil) || !errors.Is(err, test.failure) {
				t.Fatalf("saved request exists=%t err=%v", exists, err)
			}
			if test.saved && !reflect.DeepEqual(got, want) || !test.saved && got != nil {
				t.Fatalf("saved request = %+v", got)
			}
		})
	}
}

func TestSavedRequestReportsUnknownAndDamagedTasks(t *testing.T) {
	t.Run("unknown task", func(t *testing.T) {
		store, _, _ := savedRequestTask(t)
		if got, exists, err := store.SavedRequest(strings.Repeat("9", 32)); got != nil || exists || err != nil {
			t.Fatalf("unknown task = %+v, %t, %v", got, exists, err)
		}
	})
	t.Run("damaged request", func(t *testing.T) {
		store, td, _ := savedRequestTask(t)
		testfiles.Write(t, filepath.Join(td.Dir, "task.json"), []byte("{}"))
		if got, exists, err := store.SavedRequest(td.TaskID); got != nil || !exists || err == nil {
			t.Fatalf("damaged request = %+v, %t, %v", got, exists, err)
		}
	})
}

func savedRequestTask(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	store := storefixture.Open(t, taskdir.InitStore)
	request, meta, brief := taskfixture.Input(t, store.RootID)
	td, err := store.CreateTask(request.TaskID, request, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	return store, td, request
}
