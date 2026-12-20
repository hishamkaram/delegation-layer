package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	admissionsubmission "github.com/hishamkaram/delegation-layer/internal/admission/submission"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/submissionview"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/linkfault"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/sealedrunner"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	taskqueuereconcile "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/queuereconcile"
	taskstaged "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/staged"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitcommit"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
	"golang.org/x/sys/unix"
)

func TestRunProviderReturnsFailureForReceiptErrorWithOutcome(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	metaPath := filepath.Join(td.Dir, "meta.json")
	metaData, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta metarecord.MetaRecord
	if err = json.Unmarshal(metaData, &meta); err != nil {
		t.Fatal(err)
	}
	providerExecutable, err := filepath.EvalSymlinks("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	meta.ProviderExecutable = providerExecutable
	metaData, err = controlrecord.MarshalCanonical(&meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(metaPath, metaData, 0o600); err != nil {
		t.Fatal(err)
	}
	profile := PreparedProfile{
		Plan:            execution.Plan{Executable: providerExecutable, Directory: req.CanonicalCwd, Predicate: predicateref.FixturePredicateRef()},
		ObservedVersion: "fixture-v2",
		Effective:       effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("app-test"))},
		Identity: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return receiptErrorObserver{}, nil
		},
	}
	result := runProvider(controlresponse.New("dispatch"), store, td, req, profile, nil, nil, Dependencies{ResourceChecker: resourcecheck.Clear(), PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
		return profile, nil
	}})
	if result.code != 1 || !errors.Is(result.err, errInjectedReceipt) {
		t.Fatalf("receipt failure was not operational: %+v", result)
	}
	if result.response.Outcome == nil || result.response.Publication != task.PublicationRejected.String() {
		t.Fatalf("provider outcome was not preserved with receipt failure: %+v", result.response)
	}
}

func TestOrdinarySubmissionReceiptFailureRepairsThroughStatusWithoutResubmit(t *testing.T) {
	const numericTaskID int64 = 7

	fixture := newOrdinarySubmissionReceiptFailureFixture(t)
	receiptErr := errors.New("ordinary supervisor receipt publication failed")
	result := submitOrdinarySubmissionReceiptFailure(t, fixture, receiptErr)
	assertOrdinarySubmissionReceiptSubmission(t, fixture, result, receiptErr, numericTaskID)
	assertOrdinarySubmissionReceiptResponse(t, fixture, result)
	repairOrdinarySubmissionReceiptFailure(t, fixture, numericTaskID)
}

func TestDispatchPartialTaskPreservesBriefSource(t *testing.T) {
	t.Run("inline", func(t *testing.T) {
		fixture := newOrdinarySubmissionReceiptFailureFixture(t)
		got := fixture.dispatchWithChangedBrief(t, true)
		if got.err != nil || got.response.Admission != task.AdmissionAdmitted.String() {
			t.Fatalf("inline repair: admission=%s err=%v", got.response.Admission, got.err)
		}
		if _, err := fixture.td.ReadSupervisorReceipt(); err != nil {
			t.Fatal(err)
		}
		assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
	})
	t.Run("file", func(t *testing.T) {
		fixture := newOrdinarySubmissionReceiptFailureFixture(t)
		got := fixture.dispatchWithChangedBrief(t, false)
		_, statErr := os.Stat(filepath.Join(fixture.td.Dir, "meta.json"))
		if got.err == nil || !task.RecordAbsent(statErr) {
			t.Fatalf("changed file allowed repair: dispatch=%v metadata=%v", got.err, statErr)
		}
		assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
	})
}

// At preparation the request has already captured the input digest. Byte
// input is a snapshot, while a file must still match on re-read.
func (f *ordinarySubmissionReceiptFailureFixture) dispatchWithChangedBrief(t *testing.T, inline bool) commandResult {
	t.Helper()
	brief, err := os.ReadFile(filepath.Join(f.td.Dir, "brief.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(f.td.Dir, "meta.json")); err != nil {
		t.Fatal(err)
	}
	args := Arguments{Values: commandinput.Values{Command: "dispatch", Root: f.store.Root, TaskID: f.req.TaskID, Provider: f.req.Provider, Config: f.req.RequestedConfig, Cwd: f.req.CanonicalCwd, Runner: f.runner, PueueConfig: f.supervisor.Binding().ConfigPath}}
	if inline {
		args.BriefBytes = brief
	} else {
		args.Brief = filepath.Join(t.TempDir(), "brief")
		testfile.Write(t, args.Brief, brief)
	}
	deps := f.partialDispatchDependencies(t)
	prepare := deps.PrepareProfile
	changed := false
	deps.PrepareProfile = func(saved taskspec.TaskRecord) (PreparedProfile, error) {
		changed = true
		if inline {
			clear(brief)
		} else {
			testfile.Write(t, args.Brief, []byte("changed"))
		}
		return prepare(saved)
	}
	got := dispatchContext(t.Context(), args, deps.normalized())
	if !changed {
		t.Fatal("did not reach preparation")
	}
	return got
}

func TestOrdinaryStagedRecoveryAcceptsRunningRaceOnlyWithDurableReceipt(t *testing.T) {
	fixture := newOrdinarySubmissionReceiptFailureFixture(t)
	var err error
	fixture.permit, err = fixture.td.ReserveSubmissionContext(t.Context(), fixture.supervisor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	response := controlresponse.New("dispatch")
	response.RootID, response.TaskID, response.TaskRecord = fixture.req.RootID, fixture.req.TaskID, "created"
	result := commandOutcome(submissionview.Result(response, submitcommit.SubmitWithClient(fixture.td, fixture.req, &fixture.meta, fixture.supervisor, fixture.runner, fixture.permit)))
	if result.err != nil || result.code != 0 {
		t.Fatalf("initial staged submission = %+v", result)
	}
	receipt, err := fixture.td.ReadSupervisorReceipt()
	if err != nil {
		t.Fatal(err)
	}
	numericTaskID := receipt.NumericTaskID
	identity := queueprotocol.Identity{
		RootID: receipt.RootID, TaskID: receipt.TaskID,
		SpecSHA256: receipt.SpecSHA256, MetaSHA256: receipt.MetaSHA256,
		NumericTaskID: &numericTaskID,
	}
	stale := queueobservation.Observation{
		Matched: true, State: queueprotocol.StateStashed, Group: "default",
		Identity: identity, Binding: receipt.SupervisorRef(), NumericTaskID: numericTaskID,
	}
	runnerqueue.Running(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, numericTaskID)
	recovered, err := taskstaged.RecoverStagedSubmission(t.Context(), fixture.stateRoot, fixture.td, fixture.supervisor, stale)
	if err != nil || !recovered.Matched || recovered.State != queueprotocol.StateRunning || recovered.NumericTaskID != numericTaskID {
		t.Fatalf("running staged recovery race = %+v, err %v", recovered, err)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "enqueue", 1)
}

func TestReconcileStatusRefusesQueueObservationWithoutDurableReceipt(t *testing.T) {
	fixture := newOrdinarySubmissionReceiptFailureFixture(t)
	// Seeds a submission whose add was never observed.
	permit, err := fixture.td.PrepareSubmission(fixture.supervisor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	consumeErr := permit.Consume()
	if err = errors.Join(consumeErr, permit.Release()); err != nil {
		t.Fatal(err)
	}

	const numericTaskID int64 = 7
	runnerqueue.Running(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, numericTaskID)
	_, _, spec, metaHash, err := fixture.td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	response := controlresponse.New("status")
	var observed projected.Observation
	observation, reconcileErr := taskqueuereconcile.ReconcileStatusWithClient(
		t.Context(), fixture.stateRoot, fixture.td, fixture.req, &fixture.meta,
		spec, metaHash, fixture.supervisor, &observed,
	)
	taskview.Apply(&response, observed, fixture.stateRoot)
	if !observation.Matched || observation.State != queueprotocol.StateRunning {
		t.Fatalf("queue observation was not reproduced: %+v", observation)
	}
	if !errors.Is(reconcileErr, task.ErrEvidenceFault) || !errors.Is(reconcileErr, os.ErrNotExist) {
		t.Fatalf("queue-only admission error = %v, want missing durable evidence", reconcileErr)
	}
	if response.Admission != task.AdmissionUnknown.String() {
		t.Fatalf("queue-only admission = %q, want unknown", response.Admission)
	}
	if _, err = fixture.td.ReadSupervisorReceipt(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("queue observation created admission authority: %v", err)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "enqueue", 0)
}

type ordinarySubmissionReceiptFailureFixture struct {
	stateRoot  string
	store      *taskdir.Store
	supervisor *pueue.Client
	options    pueue.Options
	statusPath string
	commandLog string
	runner     string
	req        *taskspec.TaskRecord
	meta       metarecord.MetaRecord
	td         *taskdir.TaskDir
	permit     *taskdir.SubmissionReservation
}

func (f *ordinarySubmissionReceiptFailureFixture) partialDispatchDependencies(t *testing.T) Dependencies {
	t.Helper()
	options := f.options
	options.ControlOwnerExecutable = applaunch.Executable(t)
	binding := f.supervisor.Binding()
	return Dependencies{
		ResourceChecker: resourcecheck.Clear(), Environment: []string{"DELEGATE_PUEUE_CONFIG=" + binding.ConfigPath},
		InitialSupervisorExecutable: binding.ClientExecutable, SupervisorOptions: options, RunnerExecutable: f.runner,
		PrepareProfile: func(request taskspec.TaskRecord) (PreparedProfile, error) {
			return fixtureturn.ExecutionProfile(&request, "/usr/bin/true", nil), nil
		},
	}
}

func newOrdinarySubmissionReceiptFailureFixture(t *testing.T) *ordinarySubmissionReceiptFailureFixture {
	t.Helper()
	fixture := &ordinarySubmissionReceiptFailureFixture{stateRoot: supervisorfixturepaths.CanonicalTempDir(t)}
	store, err := taskdir.InitStore(fixture.stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	fixture.store = store
	t.Cleanup(func() {
		fixture.releaseSubmissionResources(func(releaseErr error) {
			t.Error(releaseErr)
		})
		if fixture.supervisor != nil {
			if closeErr := fixture.supervisor.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})

	fixture.supervisor, fixture.options, fixture.statusPath, fixture.commandLog = newOrdinarySubmissionReceiptSupervisor(t)
	fixture.runner = filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "runner")
	execfixture.WriteExecutable(t, fixture.runner, "#!/bin/sh\nexit 0\n")
	workspace, err := filepath.EvalSymlinks(supervisorfixturepaths.CanonicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("ordinary submission receipt recovery")
	taskID := strings.Repeat("7", 32)
	requested := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	fixture.req = &taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: taskID,
		Provider: "fixture:test", Mode: "read-only", CanonicalCwd: workspace,
		RequestedConfig: requested, BudgetNanos: int64(time.Minute),
		BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief)),
	}
	profile := fixtureturn.ExecutionProfile(fixture.req, "/usr/bin/true", nil)
	fixture.meta = taskmeta.NewMeta(*fixture.req, profile, fixture.supervisor.Binding(), fixture.runner, metarecord.RunnerOwnershipCustom, "app-test")
	fixture.td, err = store.CreateTask(taskID, fixture.req, brief, &fixture.meta)
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func (f *ordinarySubmissionReceiptFailureFixture) releaseSubmissionResources(report func(error)) {
	if f.store != nil {
		f.store.SetFaultInjector(nil)
	}
	if f.permit != nil {
		if err := f.permit.Release(); err != nil {
			report(err)
		} else {
			f.permit = nil
		}
	}
	if f.td != nil {
		if err := f.td.Close(); err != nil {
			report(err)
		} else {
			f.td = nil
		}
	}
	if f.store != nil {
		if err := f.store.Close(); err != nil {
			report(err)
		} else {
			f.store = nil
		}
	}
}

func submitOrdinarySubmissionReceiptFailure(t *testing.T, fixture *ordinarySubmissionReceiptFailureFixture, receiptErr error) commandResult {
	t.Helper()
	fixture.store.SetFaultInjector(&ordinarySupervisorReceiptFault{err: receiptErr})
	var err error
	fixture.permit, err = fixture.td.ReserveSubmissionContext(t.Context(), fixture.supervisor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	response := controlresponse.New("dispatch")
	response.RootID, response.TaskID, response.TaskRecord = fixture.req.RootID, fixture.req.TaskID, "created"
	result := commandOutcome(submissionview.Result(response, submitcommit.SubmitWithClient(fixture.td, fixture.req, &fixture.meta, fixture.supervisor, fixture.runner, fixture.permit)))
	return commandOutcome(submissionview.MarkFailure(result.response, result.code, result.err))
}

func assertOrdinarySubmissionReceiptSubmission(t *testing.T, fixture *ordinarySubmissionReceiptFailureFixture, result commandResult, receiptErr error, numericTaskID int64) {
	t.Helper()
	var err error
	if result.code != 1 || !errors.Is(result.err, receiptErr) {
		t.Fatalf("receipt publication failure was not operational: %+v", result)
	}
	if !fixture.permit.IsConsumed() {
		t.Fatal("successful supervisor add did not consume the submission permit")
	}
	if result.response.Admission != task.AdmissionAdmitted.String() || result.response.Supervisor == nil || result.response.Supervisor.NumericTaskID == nil || *result.response.Supervisor.NumericTaskID != numericTaskID {
		t.Fatalf("successful add was not preserved as admitted with its numeric receipt: %+v", result.response)
	}
	if _, err = fixture.td.ReadSubmission(); err != nil {
		t.Fatalf("submission intent was not retained: %v", err)
	}
	if _, err = fixture.td.ReadSupervisorReceipt(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed receipt publication unexpectedly became durable: %v", err)
	}
}

func assertOrdinarySubmissionReceiptResponse(t *testing.T, fixture *ordinarySubmissionReceiptFailureFixture, result commandResult) {
	t.Helper()
	var err error
	var firstOutput bytes.Buffer
	if err = responsejson.WriteResponse(&firstOutput, "dispatch", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var firstResponse controlresponse.Envelope
	if err = json.Unmarshal(firstOutput.Bytes(), &firstResponse); err != nil {
		t.Fatal(err)
	}
	if firstResponse.Admission != task.AdmissionAdmitted.String() || firstResponse.Failure == nil || firstResponse.Failure.Code != "task_operation_failed" || firstResponse.Failure.Stage != "record-submission-evidence" || firstResponse.Failure.NextAction != "check_status" {
		t.Fatalf("receipt failure lost its admitted operational recovery contract: %+v", firstResponse)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
}

func repairOrdinarySubmissionReceiptFailure(t *testing.T, fixture *ordinarySubmissionReceiptFailureFixture, numericTaskID int64) {
	t.Helper()
	fixture.releaseSubmissionResources(func(err error) {
		t.Fatal(err)
	})

	runnerqueue.Stashed(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, numericTaskID)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"status", fixture.req.TaskID, "--root", fixture.stateRoot, "--json"}, &stdout, &stderr, Dependencies{ResourceChecker: resourcecheck.Clear(), SupervisorOptions: fixture.options})
	if code != 0 {
		t.Fatalf("status repair exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var statusResponse controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &statusResponse); err != nil {
		t.Fatal(err)
	}
	if statusResponse.Admission != task.AdmissionAdmitted.String() || statusResponse.Supervisor == nil || statusResponse.Supervisor.NumericTaskID == nil || *statusResponse.Supervisor.NumericTaskID != numericTaskID {
		t.Fatalf("status did not preserve the existing admission: %+v", statusResponse)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "enqueue", 1)

	reopened, err := taskdir.OpenStore(fixture.stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	reopenedTask, err := reopened.OpenTask(fixture.req.TaskID)
	if err != nil {
		if closeErr := reopened.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal(err)
	}
	defer lifecyclefixture.CloseAppTestTask(t, reopened, reopenedTask)
	receipt, err := reopenedTask.ReadSupervisorReceipt()
	if err != nil {
		t.Fatal(err)
	}
	if receipt.NumericTaskID != numericTaskID {
		t.Fatalf("status repaired the wrong supervisor receipt: %+v", receipt)
	}
}

func newOrdinarySubmissionReceiptSupervisor(t *testing.T) (*pueue.Client, pueue.Options, string, string) {
	t.Helper()
	base := supervisorfixturepaths.CanonicalTempDir(t)
	executable := filepath.Join(base, "pueue")
	configPath := filepath.Join(base, "pueue.json")
	statusPath := filepath.Join(base, "status.json")
	commandLog := filepath.Join(base, "commands.log")
	execfixture.WriteExecutable(t, executable, `#!/bin/sh
set -eu
command=
help=false
for arg in "$@"; do
  case "$arg" in
    --version|status|add|enqueue) command="$arg" ;;
    --help) help=true ;;
  esac
done
if [ "$help" = true ]; then
  command="${command}-help"
fi
printf '%s\n' "$command" >> "$FAKE_COMMAND_LOG"
case "$command" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  status) cat "$FAKE_STATUS_PATH" ;;
  add-help) printf '%s\n' '--stashed --print-task-id' ;;
  enqueue-help) printf '%s\n' 'Usage: pueue enqueue <TASK_IDS>...' ;;
  add) printf '%s\n' '7' ;;
  enqueue)
    if [ -f "$0.hold" ]; then
      printf 'ready' > "$0.enqueued"
      attempts=0
      while [ -f "$0.hold" ]; do
        attempts=$((attempts+1))
        [ "$attempts" -lt 1200 ] || exit 65
        sleep 0.025
      done
    fi ;;
  *) exit 64 ;;
esac
`)
	config, err := json.Marshal(map[string]any{"shared": map[string]string{
		"pueue_directory":    filepath.Join(base, "data"),
		"runtime_directory":  filepath.Join(base, "runtime"),
		"unix_socket_path":   filepath.Join(base, "runtime", "pueue.sock"),
		"alias_file":         filepath.Join(base, "aliases"),
		"pid_path":           filepath.Join(base, "runtime", "pueue.pid"),
		"shared_secret_path": filepath.Join(base, "secret"),
		"daemon_cert":        filepath.Join(base, "cert"),
		"daemon_key":         filepath.Join(base, "key"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, configPath, config)
	testfile.Write(t, statusPath, []byte(`{"tasks":{},"groups":{}}`))
	options := pueue.Options{
		Environment:        append(controlenv.Snapshot(os.Environ()), "FAKE_COMMAND_LOG="+commandLog, "FAKE_STATUS_PATH="+statusPath),
		ObservationTimeout: pueue.DefaultObservationTimeout,
	}
	supervisor, err := pueue.Bind(t.Context(), executable, configPath, options)
	if err != nil {
		t.Fatal(err)
	}
	return supervisor, options, statusPath, commandLog
}

func assertOrdinarySubmissionCommandCount(t *testing.T, path, command string, want int) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range strings.Split(string(data), "\n") {
		if entry == command {
			count++
		}
	}
	if count != want {
		t.Fatalf("supervisor command %q count=%d, want %d; log=%q", command, count, want, data)
	}
}

var errInjectedReceipt = errors.New("receipt completion failed")

type receiptErrorObserver struct{}

func (receiptErrorObserver) Observe([]byte)  {}
func (receiptErrorObserver) Complete() error { return errInjectedReceipt }

type ordinarySupervisorReceiptFault struct {
	faultfixture.BaseFaultInjector
	err error
}

func (f *ordinarySupervisorReceiptFault) OnLink(_, destination string) error {
	if filepath.Base(destination) == "supervisor.ref.json" {
		return f.err
	}
	return nil
}

var _ taskdir.FaultInjector = (*ordinarySupervisorReceiptFault)(nil)

// A matched add whose receipt links but fails its proof establishes no
// admission: the response reports neither admitted nor a numeric row, does
// not reread the inspection, and keeps the uncertainty. The add is not
// repeated, and status repairs the row once the proof succeeds.
func TestOrdinarySubmissionUnprovenReceiptReportsNoAdmission(t *testing.T) {
	const numericTaskID int64 = 7

	fixture := newOrdinarySubmissionReceiptFailureFixture(t)
	fixture.store.SetFaultInjector(&ordinarySupervisorReceiptProofFault{})
	var err error
	fixture.permit, err = fixture.td.ReserveSubmissionContext(t.Context(), fixture.supervisor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	submitted := submitcommit.SubmitWithClient(fixture.td, fixture.req, &fixture.meta, fixture.supervisor, fixture.runner, fixture.permit)
	fixture.store.SetFaultInjector(nil)
	if !errors.Is(submitted.Failure, prooferr.ErrUncertainDurability) {
		t.Fatalf("submission over an unproven receipt = %v, want uncertain durability", submitted.Failure)
	}
	if submitted.Admission == task.AdmissionAdmitted || submitted.Supervisor != nil || submitted.LivenessObserved || submitted.Liveness != task.LivenessUndetermined || submitted.Inspection != nil {
		t.Fatalf("unproven receipt projected admission %s, supervisor %+v, liveness %v, inspection %+v", submitted.Admission, submitted.Supervisor, submitted.Liveness, submitted.Inspection)
	}
	response := controlresponse.New("dispatch")
	response.RootID, response.TaskID, response.TaskRecord = fixture.req.RootID, fixture.req.TaskID, "created"
	result := commandOutcome(submissionview.MarkFailure(submissionview.Result(response, submitted)))
	var output bytes.Buffer
	if err = responsejson.WriteResponse(&output, "dispatch", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var written controlresponse.Envelope
	if err = json.Unmarshal(output.Bytes(), &written); err != nil {
		t.Fatal(err)
	}
	if written.Admission == task.AdmissionAdmitted.String() || written.Failure == nil || written.Failure.Stage == "record-submission-evidence" {
		t.Fatalf("unproven receipt response = %+v failure %+v", written, written.Failure)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "enqueue", 0)
	repairOrdinarySubmissionReceiptFailure(t, fixture, numericTaskID)
}

// ordinarySupervisorReceiptProofFault links the receipt and fails its proof.
type ordinarySupervisorReceiptProofFault struct {
	faultfixture.BaseFaultInjector
}

func (ordinarySupervisorReceiptProofFault) OnPostLinkDirBarrier(destination string) error {
	if filepath.Base(destination) == "supervisor.ref.json" {
		return errors.New("injected receipt proof failure")
	}
	return nil
}

// A runner can finish under its run lease while dispatch still owns the
// admission lease. Proving the receipt before enqueue cannot prove a winner
// published later, before dispatch constructs its response.
func TestOrdinarySubmissionProvesWinnerAfterEnqueue(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{{"confirmed", nil}, {"failed proof", unix.EIO}} {
		t.Run(test.name, func(t *testing.T) {
			f := newOrdinarySubmissionReceiptFailureFixture(t)
			proof := &submissionWinnerProof{dir: f.td.Dir, err: test.err}
			f.store.SetFaultInjector(proof)
			submitted := submitWithVisibleWinner(t, f, proof)
			f.store.SetFaultInjector(nil)
			response := controlresponse.New("dispatch")
			response.RootID, response.TaskID, response.TaskRecord = f.req.RootID, f.req.TaskID, "created"
			got := commandOutcome(submissionview.MarkFailure(submissionview.Result(response, submitted)))
			assertOrdinarySubmissionCommandCount(t, f.commandLog, "add", 1)
			assertOrdinarySubmissionCommandCount(t, f.commandLog, "enqueue", 1)
			requireOneWinnerProofAfterAdmission(t, got, proof)
			if test.err == nil {
				if got.code != 0 || got.err != nil || got.response.Publication != task.PublicationCommitted.String() || got.response.Outcome == nil {
					t.Fatalf("confirmed dispatch = %+v, %v", got.response, got.err)
				}
				return
			}
			requireUnprovenWinnerWithheld(t, got, submitted.Inspection, test.err)
			retry, err := f.td.InspectDurableContext(t.Context())
			if err != nil || !retry.Terminal() || retry.Publication != task.PublicationCommitted {
				t.Fatalf("retry = %+v, %v", retry, err)
			}
		})
	}
}

func requireUnprovenWinnerWithheld(t *testing.T, got commandResult, inspection *taskfacts.TaskInspection, proofErr error) {
	t.Helper()
	if got.code == 0 || !errors.Is(got.err, prooferr.ErrUncertainDurability) || !errors.Is(got.err, proofErr) {
		t.Fatalf("failed winner proof = code %d, %v", got.code, got.err)
	}
	if inspection != nil || got.response.Publication != task.PublicationUnknown.String() ||
		got.response.Outcome != nil || got.response.Payload != nil || got.response.EvidenceSHA256 != "" {
		t.Fatalf("dispatch with unproven winner = code %d, %+v, %v", got.code, got.response, got.err)
	}
}

func requireOneWinnerProofAfterAdmission(t *testing.T, got commandResult, proof *submissionWinnerProof) {
	t.Helper()
	if got.response.Admission != task.AdmissionAdmitted.String() || got.response.Supervisor == nil ||
		got.response.Supervisor.NumericTaskID == nil || *got.response.Supervisor.NumericTaskID != 7 {
		t.Fatalf("lost proven admission: %q supervisor=%+v", got.response.Admission, got.response.Supervisor)
	}
	if proof.calls != 1 {
		t.Fatalf("dispatch after %d winner proofs: publication=%q outcome=%t code=%d err=%v", proof.calls, got.response.Publication, got.response.Outcome != nil, got.code, got.err)
	}
}

type submissionWinnerProof struct {
	faultfixture.BaseFaultInjector
	dir   string
	err   error
	armed atomic.Bool
	calls int
}

func (f *submissionWinnerProof) OnDirBarrier(path string) error {
	if f.armed.Load() && path == f.dir {
		f.calls++
		return f.err
	}
	return nil
}

func submitWithVisibleWinner(t *testing.T, f *ordinarySubmissionReceiptFailureFixture, proof *submissionWinnerProof) submissionresult.SubmissionResult {
	t.Helper()
	binding := f.supervisor.Binding()
	var err error
	f.permit, err = f.td.ReserveSubmissionContext(t.Context(), binding)
	if err != nil {
		t.Fatal(err)
	}
	hold := binding.ClientExecutable + ".hold"
	testfile.Write(t, hold, nil)
	done := make(chan struct{})
	var submitted submissionresult.SubmissionResult
	go func() {
		defer close(done)
		submitted = submitcommit.SubmitWithClient(f.td, f.req, &f.meta, f.supervisor, f.runner, f.permit)
	}()
	release := sync.OnceFunc(func() {
		if removeErr := os.Remove(hold); removeErr != nil {
			t.Error(removeErr)
		}
		<-done
	})
	defer release()
	eventfixture.WaitForTestFileContent(t, binding.ClientExecutable+".enqueued", "ready")
	publishDuringSubmission(t, f)
	proof.armed.Store(true)
	release()
	return submitted
}

func publishDuringSubmission(t *testing.T, f *ordinarySubmissionReceiptFailureFixture) {
	t.Helper()
	store, err := taskdir.OpenStore(f.stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	td, err := store.OpenTask(f.req.TaskID)
	if err != nil {
		t.Fatal(errors.Join(err, store.Close()))
	}
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil || receipt.NumericTaskID != 7 {
		t.Fatalf("receipt before start = %+v, %v", receipt, err)
	}
	other, err := td.ReserveSubmissionContext(t.Context(), f.supervisor.Binding())
	if other != nil || !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("expected dispatch to own admission during enqueue, got %v", err)
	}
	permit := sealedrunner.Seal(t, td)
	fault := &linkfault.Outcome{}
	store.SetFaultInjector(fault)
	outcome, verdictErr, publishErr := td.Finalize(predicateref.FixturePredicateRef())
	store.SetFaultInjector(nil)
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	if outcome != nil || verdictErr != nil || !errors.Is(publishErr, prooferr.ErrUncertainDurability) || fault.Calls() == 0 {
		t.Fatalf("winner publication = %+v, %v, %v", outcome, verdictErr, publishErr)
	}
}

// Borrowed validation reuses the open admission store only while the root
// pathname still binds the same validated root metadata.
func TestBorrowedSubmissionValidationAcceptsUnchangedRootAndKeepsStoreOpen(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	meta := &metarecord.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
	observe := submissionValidationRootContext(Dependencies{ResourceChecker: resourcecheck.Clear()})
	if err := admissionsubmission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable); err != nil {
		t.Fatalf("unchanged root rejected: %v", err)
	}
	if err := admissionsubmission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, "/tmp/other-runner", "/tmp/other-runner"); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("different worker crossed recorded binding: %v", err)
	}
	if _, err := store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("borrowed store was closed by validation: %v", err)
	}
}

func TestBorrowedSubmissionValidationRefusesChangedRootIdentity(t *testing.T) {
	err := validateWithReplacedRootRecord(t, func(data []byte, rootID string) []byte {
		return []byte(strings.Replace(string(data), rootID, strings.Repeat("e", 32), 1))
	})
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed root identity was not refused as a mismatch: %v", err)
	}
}

func TestBorrowedSubmissionValidationRefusesMalformedRootRecord(t *testing.T) {
	err := validateWithReplacedRootRecord(t, func([]byte, string) []byte { return []byte("{not json") })
	if err == nil || !strings.Contains(err.Error(), "root.json") {
		t.Fatalf("malformed root metadata was not refused by its re-read: %v", err)
	}
}

// validateWithReplacedRootRecord replaces root.json under a borrowed store and
// runs the borrowed validation once.
func validateWithReplacedRootRecord(t *testing.T, replace func(data []byte, rootID string) []byte) error {
	t.Helper()
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	rootRecord := filepath.Join(store.Root, "root.json")
	data, err := os.ReadFile(rootRecord)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(rootRecord); err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, rootRecord, replace(data, store.RootID))
	meta := &metarecord.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
	observe := submissionValidationRootContext(Dependencies{ResourceChecker: resourcecheck.Clear()})
	return admissionsubmission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable)
}

func TestBorrowedSubmissionValidationRefusesReplacedRoot(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	moved := store.Root + ".moved"
	if err := os.Rename(store.Root, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(store.Root); err != nil {
			t.Error(err)
		}
		if err := os.Rename(moved, store.Root); err != nil {
			t.Error(err)
		}
	})
	if err := os.CopyFS(store.Root, os.DirFS(moved)); err != nil {
		t.Fatal(err)
	}
	meta := &metarecord.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
	observe := submissionValidationRootContext(Dependencies{ResourceChecker: resourcecheck.Clear()})
	// The borrowed store's own pin refuses the new directory identity before any re-read.
	err := admissionsubmission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable)
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("replaced root was not refused as a mismatch: %v", err)
	}
}

// A valid borrowed pin is still refused when the fresh observation names a
// different root: the comparison, not the borrowed pin, decides.
func TestBorrowedSubmissionValidationRefusesADifferentObservedRoot(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	other, otherTask, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, other, otherTask)
	observed := 0
	observe := func(ctx context.Context, _ string) (taskdir.RootPin, error) {
		observed++
		return other.PinRootContext(ctx)
	}
	meta := &metarecord.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
	err := admissionsubmission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable)
	if observed != 1 || !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("different observed root was not refused by the comparison: observed=%d err=%v", observed, err)
	}
}

// A full store reopen refuses a root whose maintenance lock is gone or unsafe,
// with a typed evidence fact; borrowed validation must refuse the same, and
// also a lock replaced since the store opened, before any permit.
func TestBorrowedSubmissionValidationRefusesLostMaintenanceLock(t *testing.T) {
	cases := map[string]error{"missing": os.ErrNotExist, "unsafe-mode": task.ErrEvidenceFault, "replaced": taskfault.ErrIdentityMismatch}
	for change, want := range cases {
		t.Run(change, func(t *testing.T) {
			store, td, req := lifecyclefixture.NewAppTestTask(t, false)
			defer lifecyclefixture.CloseAppTestTask(t, store, td)
			changeMaintenanceLock(t, filepath.Join(store.Root, ".maintenance.lock"), change)
			meta := &metarecord.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
			observe := submissionValidationRootContext(Dependencies{ResourceChecker: resourcecheck.Clear()})
			err := admissionsubmission.ValidateBorrowedSubmissionRunnerContext(t.Context(), store, observe, td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable)
			if !errors.Is(err, want) {
				t.Fatalf("%s maintenance lock was not refused: %v", change, err)
			}
			var fact *controlfact.ControlFactError
			if change != "replaced" && (!errors.As(err, &fact) || fact.Name != ".maintenance.lock") {
				t.Fatalf("%s maintenance lock lost its evidence fact: %v", change, err)
			}
		})
	}
}

func changeMaintenanceLock(t *testing.T, lock, change string) {
	t.Helper()
	if change == "unsafe-mode" {
		if err := os.Chmod(lock, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if change == "replaced" {
		testfile.Write(t, lock, nil)
	}
}
