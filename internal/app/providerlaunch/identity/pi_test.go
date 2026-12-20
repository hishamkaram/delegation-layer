package identity

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pistream"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	supervisorpaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	execoutcome "github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// These tests drive the real Pi consumers (identity observer wiring, the
// execution runner, and task directory sealing)
// with synthetic JSON streams. The streams intentionally include orderings
// that isolate one consumer; they make no claim about native Pi ordering.

// piConsumerExecution is one admitted Pi task whose brief is the synthetic
// provider stream. A finite fixture executable named pi echoes its stdin, so
// the execution runner captures exactly that stream as provider stdout.
type piConsumerExecution struct {
	td      *taskdir.TaskDir
	request taskspec.TaskRecord
	profile providerprofile.PreparedProfile
}

const (
	piConsumerAgentDirEnv   = "PI_CODING_AGENT_DIR"
	piConsumerSessionDirEnv = "PI_CODING_AGENT_SESSION_DIR"
)

// isolatePiConsumerEnvironment points every input real Pi candidate
// preparation consumes (HOME, PATH and both native directory selectors) at
// fixture-owned directories, so no outer selector or user configuration is
// read. The two directories are distinct and exist, as the provider requires.
func isolatePiConsumerEnvironment(t *testing.T, base, cliDir string) (agentDir, sessionDir string) {
	t.Helper()
	home := filepath.Join(base, "home")
	agentDir, sessionDir = filepath.Join(base, "pi-agent"), filepath.Join(base, "pi-sessions")
	for _, directory := range []string{home, agentDir, sessionDir} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", cliDir)
	t.Setenv(piConsumerAgentDirEnv, agentDir)
	t.Setenv(piConsumerSessionDirEnv, sessionDir)
	return agentDir, sessionDir
}

func newPiConsumerExecution(t *testing.T, mode, stream string) piConsumerExecution {
	t.Helper()
	base := supervisorpaths.CanonicalTempDir(t)
	cliDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	execfixture.WriteExecutable(t, filepath.Join(cliDir, "pi"), "#!/bin/sh\nexec /bin/cat\n")
	agentDir, sessionDir := isolatePiConsumerEnvironment(t, base, cliDir)
	workspace := filepath.Join(base, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	catalog := nativecatalog.New()
	store, err := taskdir.InitStoreWithPredicates(filepath.Join(base, "state"), catalog.Registry())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	request, err := admissionrequest.BuildRequest(store.RootID, strings.Repeat("c", 32), picontract.Provider, workspace, taskrequest.TaskConfig{Permission: mode, Budget: "1m0s"}, []byte(stream), nil)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := catalog.Candidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	// SYNTHETIC inspection facts: they bind the fixture executable to the
	// candidate and make no claim of a runtime preflight or native Pi proof.
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: candidate.Inspection.Executable, SHA256: candidate.Inspection.ExecutableSHA256, Version: "synthetic-fixture",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := admissionprofile.FinalizeCandidate(candidate, request, facts)
	if err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{piConsumerAgentDirEnv + "=" + agentDir, piConsumerSessionDirEnv + "=" + sessionDir} {
		if !slices.Contains(profile.Plan.Environment, selector) {
			t.Fatalf("launch environment does not carry the fixture-owned selector %q", selector)
		}
	}
	supervisorRef := cleanupfixture.ContinuationSupervisorRef(store.Root, strings.Repeat("a", 64), "unix:"+filepath.Join(base, "supervisor.sock"))
	meta := taskmeta.NewMeta(request, profile, supervisorRef, "", metarecord.RunnerOwnershipManaged, "app-test")
	td, err := store.CreateTask(request.TaskID, &request, []byte(stream), &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return piConsumerExecution{td: td, request: request, profile: profile}
}

// run executes the finite provider through the production identity wiring and
// the real execution runner, which owns capture, Wait, and permit cleanup.
func (e piConsumerExecution) run(t *testing.T) execoutcome.Result {
	t.Helper()
	permit, err := e.td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	observer, err := Observer(e.profile, e.request, e.td)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := observer.(exectransport.RecordIdentityObserver); !ok {
		t.Fatalf("Pi identity observer %T is not record aware", observer)
	}
	result := execution.Run(e.td, permit, e.profile.Plan, execution.Options{Identity: observer})
	if joined := errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError); joined != nil {
		t.Fatal(joined)
	}
	if result.Outcome == nil {
		t.Fatal("execution produced no outcome")
	}
	return result
}

func TestPiConsumerRecordIdentity(t *testing.T) {
	duplicateSessionID := strings.Replace(pistream.SessionLine(pistream.Session), `"id":"`+pistream.Session+`"`, `"id":"`+pistream.Session+`","id":"223e4567-e89b-12d3-a456-426614174000"`, 1)
	cases := []struct {
		name         string
		stream       string
		wantVerdict  string
		wantIdentity bool
	}{
		{
			name:         "valid complete stream",
			stream:       pistream.Stream([]string{pistream.SessionLine(pistream.Session)}, pistream.Cycle(pistream.Answer), []string{`{"type":"agent_settled","aborted":false}`}),
			wantVerdict:  task.VerdictCommitted,
			wantIdentity: true,
		},
		{
			name:         "duplicate aborted before the sole session header",
			stream:       pistream.Stream([]string{`{"type":"agent_settled","aborted":false,"aborted":true}`, pistream.SessionLine(pistream.Session)}, pistream.Cycle(pistream.Answer)),
			wantVerdict:  task.VerdictRejected,
			wantIdentity: true,
		},
		{
			name:         "duplicate retry success before the sole session header",
			stream:       pistream.Stream([]string{`{"type":"auto_retry_end","success":true,"success":false}`, pistream.SessionLine(pistream.Session)}, pistream.Cycle(pistream.Answer)),
			wantVerdict:  task.VerdictRejected,
			wantIdentity: true,
		},
		{
			name:        "duplicate session id",
			stream:      pistream.Stream([]string{duplicateSessionID}, pistream.Cycle(pistream.Answer)),
			wantVerdict: task.VerdictRejected,
		},
	}
	for _, mode := range pistream.Modes() {
		for _, testCase := range cases {
			t.Run(mode+"/"+testCase.name, func(t *testing.T) {
				// Conflicting outer selectors must never reach candidate preparation.
				t.Setenv(piConsumerAgentDirEnv, "/tmp")
				t.Setenv(piConsumerSessionDirEnv, "/var/tmp")
				fixture := newPiConsumerExecution(t, mode, testCase.stream)
				result := fixture.run(t)
				if result.Outcome.Verdict != testCase.wantVerdict {
					t.Fatalf("verdict=%q want %q outcome=%+v", result.Outcome.Verdict, testCase.wantVerdict, result.Outcome)
				}
				assertPiConsumerAnswer(t, fixture.td, testCase.wantVerdict == task.VerdictCommitted)
				assertPiConsumerIdentity(t, fixture.td, testCase.wantIdentity)
			})
		}
	}
}

func assertPiConsumerAnswer(t *testing.T, td *taskdir.TaskDir, committed bool) {
	t.Helper()
	answer, err := os.ReadFile(filepath.Join(td.Dir, "result.txt"))
	if committed {
		if err != nil || string(answer) != pistream.Answer {
			t.Fatalf("committed answer=%q err=%v", answer, err)
		}
		return
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected task published an answer: %q %v", answer, err)
	}
}

func assertPiConsumerIdentity(t *testing.T, td *taskdir.TaskDir, want bool) {
	t.Helper()
	identity, absent, err := td.ReadProviderIdentityPresence()
	if !want {
		// Absence is reported with the underlying not-exist error.
		if !absent || !task.RecordAbsent(err) {
			t.Fatalf("identity was recorded for an ambiguous session header: absent=%t identity=%+v err=%v", absent, identity, err)
		}
		return
	}
	if err != nil || absent || identity == nil || identity.Provider != picontract.Provider || identity.ConversationID != pistream.Session {
		t.Fatalf("exact identity was not recorded: absent=%t identity=%+v err=%v", absent, identity, err)
	}
}
