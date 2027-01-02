package doctor_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/doctor"
	doctorfixture "github.com/hishamkaram/delegation-layer/internal/app/doctor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rootstatus"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"golang.org/x/sys/unix"
)

func TestDoctorPassiveObservations(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent root", true: "existing root"}[existing], func(t *testing.T) {
			self := doctorfixture.Bundle(t)
			root := filepath.Join(t.TempDir(), "state")
			if existing {
				if err := os.Mkdir(root, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			report, code := doctor.Observe(root, "", self, nil, nativecatalog.Predicates, nil)
			if code != 0 || report.Installation.Status != "observed" || report.Installation.Compatibility != "not_checked" || report.Supervisor.Liveness != "not_checked" || report.Supervisor.ActiveWork != "unknown" {
				t.Fatalf("unexpected readiness claim: %+v code=%d", report, code)
			}
			checkDoctorRootUnchanged(t, root, report, existing)
			if _, err := os.Lstat(filepath.Join(filepath.Dir(self), "launched")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("doctor launched an installed role: %v", err)
			}
		})
	}
}

func checkDoctorRootUnchanged(t *testing.T, root string, report doctor.Report, existing bool) {
	t.Helper()
	if existing {
		if report.Root.Status != "present" || report.Supervisor.Binding != "binding_absent" {
			t.Fatalf("absent binding misclassified: %+v", report)
		}
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 0 {
			t.Fatalf("doctor changed root: %v %v", entries, err)
		}
	} else if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("doctor initialized root: %v", err)
	}
}

func TestDoctorIncompleteObservationTakesPrecedenceAndRetainsBlocker(t *testing.T) {
	self := doctorfixture.Bundle(t)
	if err := os.Remove(filepath.Join(filepath.Dir(self), "pueued")); err != nil {
		t.Fatal(err)
	}
	root := privateRoot(t)
	if err := os.Mkdir(filepath.Join(root, ".supervisor"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".supervisor", "supervisor.identity.json"), []byte("malformed"), 0o600); err != nil {
		t.Fatal(err)
	}
	report, code := doctor.Observe(root, "", self, nil, nativecatalog.Predicates, nil)
	if code != 1 || report.Installation.Roles["pueued"].Status != "missing" || len(report.Issues) != 2 {
		t.Fatalf("lost precedence/facts: %+v code=%d", report, code)
	}
}

// privateRoot is a directory that Delegate accepts as a state root.
func privateRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestDoctorReportsARootThatDelegateRefuses(t *testing.T) {
	for name, test := range map[string]struct {
		mode         os.FileMode
		record, code string
	}{
		"open to all": {0o755, "", "state_root_unsafe"},
		"damaged":     {0o700, "{", "state_root_invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			root := privateRoot(t)
			if test.record != "" {
				if err := os.WriteFile(filepath.Join(root, "root.json"), []byte(test.record), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(root, test.mode); err != nil {
				t.Fatal(err)
			}
			report, code := doctor.Observe(root, "", doctorfixture.Bundle(t), nil, nativecatalog.Predicates, nil)
			found := slices.ContainsFunc(report.Issues, func(issue doctor.Issue) bool {
				return issue.Area == "root" && issue.Code == test.code && issue.NextStep != ""
			})
			if code != 2 || report.Root.Status != "present" || !found {
				t.Fatalf("exit %d, root %+v, issues %+v", code, report.Root, report.Issues)
			}
		})
	}
}

// usedRoot is an initialized state root, closed again so doctor opens it alone.
func usedRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	return root
}

func rootIssues(report doctor.Report) []doctor.Issue {
	return slices.DeleteFunc(slices.Clone(report.Issues), func(issue doctor.Issue) bool { return issue.Area != "root" })
}

// Doctor names the entry that stops supervisor commands, whichever listed
// folder holds it, and ignores a file that cannot be Delegate work. It leaves
// the state root as it was.
func TestDoctorNamesAnEntryThatStopsSupervisorCommands(t *testing.T) {
	for _, folder := range []string{"tasks", "inspections", "workspace-operations", "workspaces"} {
		t.Run(folder, func(t *testing.T) {
			root := usedRoot(t)
			if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, folder, ".DS_Store"), []byte("finder"), 0o644); err != nil {
				t.Fatal(err)
			}
			report, code := doctor.Observe(root, "", doctorfixture.Bundle(t), nil, nativecatalog.Predicates, nil)
			if code != 0 || len(report.Issues) != 0 {
				t.Fatalf("a stray file was reported: exit %d, issues %+v", code, report.Issues)
			}
			if err := os.Mkdir(filepath.Join(root, folder, "odd"), 0o700); err != nil {
				t.Fatal(err)
			}
			requireNamedEntry(t, root, folder+"/odd")
		})
	}
}

func requireNamedEntry(t *testing.T, root, entry string) {
	t.Helper()
	before := rootstatus.Snapshot(t, root)
	report, code := doctor.Observe(root, "", doctorfixture.Bundle(t), nil, nativecatalog.Predicates, nil)
	issues := rootIssues(report)
	if code != 2 || report.Root.Status != "present" || len(issues) != 1 || issues[0].Code != "state_entry_unexpected" {
		t.Fatalf("exit %d, root %+v, issues %+v", code, report.Root, report.Issues)
	}
	if next := issues[0].NextStep; !strings.Contains(next, entry) || strings.Contains(next, root) {
		t.Fatalf("next step = %q", next)
	}
	rootstatus.RequireUnchanged(t, root, before)
}

// Another command may hold the state root for long. Doctor does not wait for
// it and does not call the root damaged.
func TestDoctorDoesNotWaitForABusyStateRoot(t *testing.T) {
	root := usedRoot(t)
	holder, err := os.OpenFile(filepath.Join(root, ".maintenance.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := holder.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = unix.Flock(int(holder.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	report, code := doctor.Observe(root, "", doctorfixture.Bundle(t), nil, nativecatalog.Predicates, nil)
	issues := rootIssues(report)
	if code != 1 || report.Root.Status != "present" || len(issues) != 1 || issues[0].Code != "observation_incomplete" || !strings.Contains(issues[0].NextStep, "Another Delegate command") {
		t.Fatalf("exit %d, root %+v, issues %+v", code, report.Root, report.Issues)
	}
}

func TestDoctorArgumentsAndPublicJSON(t *testing.T) {
	for _, args := range [][]string{{"--runner", "/tmp/runner"}, {"--pueue-config=", ""}, {"--provider", "claude:print"}, {"--cwd", "/tmp"}, {"--model="}, {"--effort", "high"}, {"--review-target", "uncommitted"}, {"--permission", "workspace-write"}, {"--budget", "1m"}} {
		if _, err := app.ParseArguments(append([]string{"doctor"}, args...)); err == nil {
			t.Fatalf("accepted invalid doctor arguments: %v", args)
		}
	}
	parsed, err := app.ParseArguments([]string{"--root", "/tmp/state", "doctor", "--provider", "codex:review", "--cwd", "/tmp", "--review-target", "uncommitted", "--json"})
	if err != nil || parsed.Config.Permission != config.ModeReadOnly {
		t.Fatalf("valid request: %+v %v", parsed, err)
	}
	var output bytes.Buffer
	code := app.Run([]string{"doctor", "--root", filepath.Join(t.TempDir(), "state"), "--json"}, &output, &bytes.Buffer{}, app.Dependencies{Environment: []string{}})
	var report doctor.Report
	if err = json.Unmarshal(output.Bytes(), &report); err != nil || report.Command != "doctor" || report.SchemaVersion != 1 || len(report.Installation.Roles) != 4 || code != 2 {
		t.Fatalf("public JSON: %s code=%d err=%v", output.String(), code, err)
	}
	if code = app.Run([]string{"doctor", "--json"}, failingDoctorWriter{}, &bytes.Buffer{}, app.Dependencies{}); code != 1 {
		t.Fatalf("output failure code=%d", code)
	}
}

type failingDoctorWriter struct{}

func (failingDoctorWriter) Write([]byte) (int, error) { return 0, errors.New("output unavailable") }

func TestDoctorSchedulerAdvisoryIsSeparateFromExitAndIssues(t *testing.T) {
	root := privateRoot(t)
	directory := filepath.Join(root, ".scheduler")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "schedules.sqlite")
	if err := os.WriteFile(path, []byte("foreign database"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	report, code := doctor.Observe(root, "", doctorfixture.Bundle(t), nil, nativecatalog.Predicates, nil)
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Scheduler struct {
			Compatibility string         `json:"compatibility"`
			Verification  string         `json:"verification"`
			Issues        []doctor.Issue `json:"issues"`
		} `json:"scheduler"`
	}
	if err = json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	if code != 0 || len(report.Issues) != 0 || wire.Scheduler.Compatibility != "observation_incomplete" || wire.Scheduler.Verification != "read_only" || len(wire.Scheduler.Issues) != 1 {
		t.Fatalf("scheduler advisory missing or changed doctor policy: %s code=%d", encoded, code)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("database changed: %v", err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("created scheduler sidecars: %v %v", entries, err)
	}
}

func TestDoctorSchedulerReadsCurrentDatabaseWithoutMutation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	state, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	self := doctorfixture.Bundle(t)
	absent, code := doctor.Observe(state.Root, "", self, nil, nativecatalog.Predicates, nil)
	assertDoctorScheduler(t, absent, code, schedulestorage.CompatibilityAbsent)
	owner, err := scheduler.AcquireOwnerLease(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	if migrateErr := errors.Join(owner.Migrate(t.Context()), owner.Close()); migrateErr != nil {
		t.Fatal(migrateErr)
	}
	path := filepath.Join(state.Root, ".scheduler", "schedules.sqlite")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	report, code := doctor.Observe(state.Root, "", self, nil, nativecatalog.Predicates, nil)
	assertDoctorScheduler(t, report, code, schedulestorage.CompatibilityCompatible)
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("database changed: %v", err)
	}
}

func assertDoctorScheduler(t *testing.T, report doctor.Report, code int, want schedulestorage.Compatibility) {
	t.Helper()
	if code != 0 || len(report.Issues) != 0 || report.Scheduler.Compatibility != want || len(report.Scheduler.Issues) != 0 || report.Scheduler.Verification != "read_only" {
		t.Fatalf("scheduler report=%+v code=%d want=%s", report, code, want)
	}
}

func TestDoctorAllIssuesIsOrderedAndIndependent(t *testing.T) {
	report := doctor.Report{Scheduler: doctor.Scheduler{Issues: []doctor.Issue{{Code: "scheduler_advisory"}}}, Issues: []doctor.Issue{{Code: "root_issue"}}}
	issues := report.AllIssues()
	if len(issues) != 2 || issues[0].Code != "scheduler_advisory" || issues[1].Code != "root_issue" {
		t.Fatalf("issues=%+v", issues)
	}
	issues[0].Code = "changed"
	issues[1].Code = "changed"
	if report.Scheduler.Issues[0].Code != "scheduler_advisory" || report.Issues[0].Code != "root_issue" {
		t.Fatal("derived list aliases owner")
	}
}
