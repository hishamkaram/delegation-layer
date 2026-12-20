package connectorrequest_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
)

func moveConnectorFixtureProject(t *testing.T, f *connectorfixture.State, replace bool) {
	t.Helper()
	project := f.Request.CanonicalCwd
	moved := project + ".moved"
	t.Cleanup(func() {
		if _, err := os.Stat(moved); errors.Is(err, os.ErrNotExist) {
			return
		} else if err != nil {
			t.Error(err)
			return
		}
		if err := os.Remove(project); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
			return
		}
		if err := os.Rename(moved, project); err != nil {
			t.Error(err)
		}
	})
	if err := os.Rename(project, moved); err != nil {
		t.Fatal(err)
	}
	if replace {
		if err := os.Mkdir(project, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func forMovedConnectorProjects(t *testing.T, check func(*testing.T, *connectorfixture.State)) {
	t.Helper()
	for _, replace := range []bool{false, true} {
		name := "missing"
		if replace {
			name = "replaced"
		}
		t.Run(name, func(t *testing.T) {
			f := connectorfixture.Open(t)
			moveConnectorFixtureProject(t, f, replace)
			check(t, f)
		})
	}
}

func TestConnectorExistingControlsSurviveProjectMove(t *testing.T) {
	forMovedConnectorProjects(t, func(t *testing.T, f *connectorfixture.State) {
		for _, command := range []string{"resolve", "status"} {
			response, code := f.Public(t, invoke, command, f.Request.TaskID)
			if code != 0 || response.Connector == nil || response.Connector.Receipt == nil || response.Connector.Receipt.ProjectToken != f.ProjectToken {
				t.Fatalf("%s lost frozen task identity: %+v code=%d", command, response, code)
			}
		}
		cancelled, code := f.Public(t, invoke, "cancel", f.Request.TaskID, "--id", strings.Repeat("f", 32))
		if code != 0 || cancelled.Stop == nil || !cancelled.Stop.Requested {
			t.Fatalf("project move blocked canonical cancellation: %+v code=%d", cancelled, code)
		}
		resolved, code := f.Public(t, invoke, "resolve", f.Request.TaskID)
		if code != 0 || resolved.Connector == nil || resolved.Connector.ExecutionClosure == nil {
			t.Fatalf("project move blocked canonical closure: %+v code=%d", resolved, code)
		}
	})
}

func TestConnectorAbsentControlsSurviveProjectMove(t *testing.T) {
	forMovedConnectorProjects(t, func(t *testing.T, f *connectorfixture.State) {
		missing := strings.Repeat("e", 32)
		absent, code := f.Public(t, invoke, "resolve", missing)
		if code != 0 || absent.Connector == nil || absent.Connector.Resolution != "absent" {
			t.Fatalf("project move blocked passive absence: %+v code=%d", absent, code)
		}
		fenced, code := f.Public(t, invoke, "resolve", missing, "--fence-if-absent", "--expected-spec-sha256", strings.Repeat("b", 64))
		if code != 0 || fenced.Connector == nil || fenced.Connector.Resolution != "permanently_refused" {
			t.Fatalf("project move blocked absent fence: %+v code=%d", fenced, code)
		}
	})
}

func TestConnectorMovedProjectKeepsFrozenGuardsAndDeniesResume(t *testing.T) {
	forMovedConnectorProjects(t, func(t *testing.T, f *connectorfixture.State) {
		other, err := projectdir.Observe(t.Context(), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		otherToken, err := projecttoken.Encode(other)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"root", "project", "origin", "spec"} {
			t.Run(field, func(t *testing.T) {
				assertMovedProjectGuardRejected(t, f, otherToken, field)
			})
		}
		assertMovedProjectCannotResume(t, f)
	})
}

func assertMovedProjectGuardRejected(t *testing.T, f *connectorfixture.State, otherToken, field string) {
	t.Helper()
	wrong := *f
	args := []string{"cancel", f.Request.TaskID, "--id", strings.Repeat("f", 32)}
	switch field {
	case "root":
		wrong.RootToken = strings.Repeat("b", 64)
	case "project":
		wrong.ProjectToken = otherToken
	case "origin":
		wrong.Origin.OperationID = "another-operation"
	case "spec":
		args = append(args, "--expected-spec-sha256", strings.Repeat("b", 64))
	}
	response, code := wrong.Public(t, invoke, args...)
	if code == 0 || response.Outcome != nil || response.Stop != nil {
		t.Fatalf("moved project accepted wrong %s binding: code=%d response=%+v", field, code, response)
	}
}

func assertMovedProjectCannotResume(t *testing.T, f *connectorfixture.State) {
	t.Helper()
	_, _, spec, _, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	response, code := f.Public(t, invoke, "resolve", f.Request.TaskID, "--resume-admission", "--expected-spec-sha256", spec)
	if code == 0 || response.Outcome != nil {
		t.Fatalf("moved project resumed admission: code=%d response=%+v", code, response)
	}
	stops, err := f.Task.ReadStopRecords()
	if err != nil || len(stops) != 0 {
		t.Fatalf("failed guards created cancellation: %+v %v", stops, err)
	}
	if _, err = f.Task.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("moved project submitted work: %v", err)
	}
}

func TestConnectorAcceptedResultSurvivesProjectReplacement(t *testing.T) {
	f := connectorfixture.Open(t)
	outcome := connectorfixture.Commit(t, f.Task, "accepted answer")
	_, _, spec, _, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	descriptor, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "descriptor.json")
	testfile.Write(t, path, descriptor)
	moveConnectorFixtureProject(t, f, true)
	collected, code := f.Public(t, invoke, "collect", f.Request.TaskID, "--expected-spec-sha256", spec)
	if code != 0 || collected.Outcome == nil || collected.Outcome.Payload != outcome.Payload {
		t.Fatalf("replacement blocked accepted collection: %+v code=%d", collected, code)
	}
	response, code := f.Public(t, invoke, "result", "read", f.Request.TaskID, "--expected-spec-sha256", spec, "--expected-descriptor", path, "--limit", "64")
	if code != 0 || response.Connector == nil || response.Connector.ResultRange == nil || string(response.Connector.ResultRange.Data) != "accepted answer" {
		t.Fatalf("replacement blocked verified result: %+v code=%d", response, code)
	}
}
