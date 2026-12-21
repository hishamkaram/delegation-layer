package observe_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpermission "github.com/hishamkaram/delegation-layer/internal/task/permission"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectattempt"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentqueue"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/internal/catalogfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priortermination"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

type readOnlyQueue struct {
	calls int
	err   error
}

type lateCurrentQueue struct{}

func (lateCurrentQueue) ObserveQueue(ctx context.Context, _ taskfacts.TaskReadRecords, _ *supervisorreceipt.SupervisorReceipt) (queueobservation.Observation, error) {
	<-ctx.Done()
	return queueobservation.Observation{Matched: true, State: queueprotocol.StateRunning, NumericTaskID: 7}, nil
}

func TestCurrentObservationRejectsQueueSuccessAfterPhaseDeadline(t *testing.T) {
	store, td, request := testsupport.NewAppTestTask(t, false)
	outcome := prepareAcceptedOutcomeBeforeClosure(t, td)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	observed, err := observe.ObserveCurrentTaskContext(ctx, reader, lateCurrentQueue{}, commonprovider.Catalog{}, request.TaskID)
	if !errors.Is(err, context.DeadlineExceeded) || observed.Queue != nil || observed.Outcome == nil || observed.Outcome.EvidenceSHA256 != outcome.EvidenceSHA256 {
		t.Fatalf("late queue result became fresh or erased dated facts: queue=%+v outcome=%+v err=%v", observed.Queue, observed.Outcome, err)
	}
}

func (q *readOnlyQueue) ObserveQueue(_ context.Context, records taskfacts.TaskReadRecords, receipt *supervisorreceipt.SupervisorReceipt) (queueobservation.Observation, error) {
	q.calls++
	if records.Request == nil || receipt == nil {
		return queueobservation.Observation{}, task.ErrEvidenceFault
	}
	return queueobservation.Observation{Matched: true, State: queueprotocol.StateRunning, NumericTaskID: receipt.NumericTaskID}, q.err
}

func observationTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[path] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestCurrentObservationReportsQueueWithoutProviderLivenessOrTaskWrites(t *testing.T) {
	store, td, request := testsupport.NewAppTestTask(t, false)
	budgetfixture.PrepareAppBudgetRecords(t, td)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	before := observationTree(t, store.Root)
	queue := &readOnlyQueue{}
	result, err := observe.ObserveCurrentTaskContext(t.Context(), reader, queue, commonprovider.Catalog{}, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if queue.calls != 1 || result.Queue == nil || result.Queue.State != "running" || !result.Queue.Matched {
		t.Fatalf("current queue fact missing: %+v calls=%d", result, queue.calls)
	}
	assertUndeterminedCurrentExecution(t, result)
	if after := observationTree(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("observation changed task records, stop records, or scheduling files")
	}
}

func assertUndeterminedCurrentExecution(t *testing.T, result currentview.CurrentTaskObservation) {
	t.Helper()
	if result.Provider.Liveness != "undetermined" || result.Liveness != "undetermined" || result.Closure.State != "unproven" || result.Outcome != nil {
		t.Fatalf("queue observation invented provider execution or closure: %+v", result)
	}
	if result.Version != 1 || result.Source != "native_current" || result.ObservedAt == "" {
		t.Fatalf("current observation lacks its dated source: %+v", result)
	}
}

func TestCurrentObservationUnavailableSupervisorDoesNotRepair(t *testing.T) {
	store, td, request := testsupport.NewAppTestTask(t, false)
	budgetfixture.PrepareAppBudgetRecords(t, td)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	before := observationTree(t, store.Root)
	_, err = observe.ObserveCurrentTaskContext(t.Context(), reader, nil, commonprovider.Catalog{}, request.TaskID)
	if !errors.Is(err, currentqueue.ErrCurrentSupervisorUnavailable) {
		t.Fatalf("unavailable supervisor became success: %v", err)
	}
	if after := observationTree(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("unavailable supervisor triggered repair")
	}
}

func TestCurrentObservationPropagatesConcreteQueueFailure(t *testing.T) {
	store, td, request := testsupport.NewAppTestTask(t, false)
	budgetfixture.PrepareAppBudgetRecords(t, td)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	failure := errors.New("status transport malformed")
	queue := &readOnlyQueue{err: failure}
	result, err := observe.ObserveCurrentTaskContext(t.Context(), reader, queue, commonprovider.Catalog{}, request.TaskID)
	if !errors.Is(err, failure) || result.Queue != nil || result.Admission != "admitted" {
		t.Fatalf("failed refresh lost validated historical facts or became fresh queue data: %+v %v", result, err)
	}
}

func TestCurrentObservationConfirmedClosureDoesNotRequireSupervisor(t *testing.T) {
	store, td, request := testsupport.NewAppTestTask(t, false)
	budgetfixture.PrepareAppBudgetRecords(t, td)
	recordClosedCurrentLifetime(t, td)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	queue := &readOnlyQueue{err: currentqueue.ErrCurrentSupervisorUnavailable}
	observed, err := observe.ObserveCurrentTaskContext(t.Context(), reader, queue, commonprovider.Catalog{}, request.TaskID)
	if err != nil || queue.calls != 0 || observed.Closure.State != "closed" || observed.Provider.Liveness != "ended" {
		t.Fatalf("confirmed closure depended on supervisor availability: %+v calls=%d err=%v", observed, queue.calls, err)
	}
}

func TestCurrentObservationAcceptedResultSurvivesQueueRefreshFailureBeforeClosure(t *testing.T) {
	store, td, request := testsupport.NewAppTestTask(t, false)
	outcome := prepareAcceptedOutcomeBeforeClosure(t, td)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	failure := errors.New("supervisor transport unavailable")
	observed, err := observe.ObserveCurrentTaskContext(t.Context(), reader, &readOnlyQueue{err: failure}, commonprovider.Catalog{}, request.TaskID)
	if !errors.Is(err, failure) || observed.ObservedAt == "" || observed.Publication != "committed" || observed.Outcome == nil || observed.Outcome.EvidenceSHA256 != outcome.EvidenceSHA256 || observed.FailureCode != "" || observed.Closure.State != "unproven" {
		t.Fatalf("refresh fault erased accepted Native outcome or fabricated closure: %+v %v", observed, err)
	}
}

func TestCurrentObservationCompletedContinuationMatchesCanonicalPredecessor(t *testing.T) {
	for _, collected := range []bool{false, true} {
		t.Run(fmt.Sprint(collected), func(t *testing.T) { checkCompletedCurrentContinuation(t, collected) })
	}
}

func checkCompletedCurrentContinuation(t *testing.T, collected bool) {
	t.Helper()
	store, td, request := currentContinuationFixture(t)
	recordClosedCurrentLifetime(t, td)
	if collected {
		if _, err := collectattempt.CollectAttemptContext(t.Context(), td, predicateref.FixturePredicateRef()); err != nil {
			t.Fatal(err)
		}
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	before := observationTree(t, store.Root)
	if collected {
		// The actual admission owner accepts this terminal first turn.
		// It has no prior claim to hand off or mutate.
		if err = priortermination.PredecessorTerminatedContext(t.Context(), store.Root, td, request, superroute.SupervisorOptions{}); err != nil {
			t.Fatalf("canonical terminal predecessor refused: %v", err)
		}
	}
	observed, err := observe.ObserveCurrentTaskContext(t.Context(), reader, nil, catalogfixture.Native(t), request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if collected {
		assertCompletedCurrentOffer(t, observed.Continuation, request.TaskID)
	} else if observed.Continuation != nil || observed.Outcome != nil {
		t.Fatalf("sealed uncollected turn advertised handoff: %+v", observed)
	}
	if after := observationTree(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("passive continuation performed collection or session handoff")
	}
}

func assertCompletedCurrentOffer(t *testing.T, offer *currentview.CurrentContinuation, id string) {
	t.Helper()
	if offer == nil || !offer.Resumable || offer.Mode != "native" || offer.SessionSource != sessionref.ContinuationSessionObserved || offer.PredecessorTaskID != id {
		t.Fatalf("accepted completed predecessor lost passive continuation: %+v", offer)
	}
}

func currentContinuationFixture(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	store, template, _ := testsupport.NewAppTestTask(t, false)
	request, meta, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID, meta.TaskID = strings.Repeat("d", 32), strings.Repeat("d", 32)
	meta.RunnerExecutable, meta.EnvironmentRecorded = "/tmp/current-continuation-unused-runner", true
	meta.Environment = []string{}
	td, err := store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	for _, operation := range []func() error{permit.Consume, func() error { return td.RecordStarted(0) }, func() error {
		return td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: request.Provider, ConversationID: "completed-session"})
	}, func() error { return td.WriteRawFiles("completed answer\n", "") }} {
		if err = operation(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	return store, td, request
}

func prepareAcceptedOutcomeBeforeClosure(t *testing.T, td *taskdir.TaskDir) *taskoutcome.OutcomeRecord {
	t.Helper()
	prepareCurrentSubmission(t, td)
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := permit.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if operationErr := permit.Consume(); operationErr != nil {
		t.Fatal(operationErr)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = td.WriteRawFiles("accepted answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if operationErr := permit.Release(); operationErr != nil {
		t.Fatal(operationErr)
	}
	outcome, err := collectattempt.CollectAttemptContext(t.Context(), td, predicateref.FixturePredicateRef())
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

func prepareCurrentSubmission(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	req, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	submission, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := submission.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if operationErr := submission.Consume(); operationErr != nil {
		t.Fatal(operationErr)
	}
	if operationErr := submission.Release(); operationErr != nil {
		t.Fatal(operationErr)
	}
	observedReceipt, err := (queueobservation.Observation{Matched: true, NumericTaskID: 7, Binding: meta.SupervisorConfig, Identity: queueidentity.TaskIdentity(req, meta, spec, metaHash, nil)}).Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = td.RecordSupervisorReceipt(*observedReceipt); err != nil {
		t.Fatal(err)
	}
}

func TestCurrentObservationExecutionPreservesStoredPermissionIntent(t *testing.T) {
	for _, interactive := range []bool{false, true} {
		t.Run(fmt.Sprint(interactive), func(t *testing.T) {
			assertCurrentExecutionProjection(t, interactive)
		})
	}
}

func assertCurrentExecutionProjection(t *testing.T, interactive bool) {
	t.Helper()
	store, original, _ := testsupport.NewAppTestTask(t, false)
	request, meta, err := original.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID = strings.Repeat("e", 32)
	request.RequestedConfig.Interactive = interactive
	request.RequestedConfig.PermissionIntent = &taskpermission.PermissionIntent{Policy: "gateway-v2", Requested: "read-only"}
	meta.TaskID, meta.RequestedConfig = request.TaskID, request.RequestedConfig
	td, err := store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	observed, err := observe.ObserveCurrentTaskContext(t.Context(), reader, nil, commonprovider.Catalog{}, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	assertRecordedCurrentExecution(t, observed.Execution, meta.EffectiveConfig)
	assertInteractiveExecutionJSON(t, observed.Execution, interactive)
	observed.Execution.PermissionIntent.Requested = "unrestricted"
	reloaded, err := reader.ReadTaskReadRecords(t.Context(), request.TaskID)
	if err != nil || reloaded.Request.RequestedConfig.PermissionIntent.Requested != "read-only" {
		t.Fatalf("observation mutated canonical permission intent: %+v %v", reloaded, err)
	}
}

func assertInteractiveExecutionJSON(t *testing.T, execution *currentview.CurrentExecutionObservation, interactive bool) {
	t.Helper()
	data, err := json.Marshal(execution)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	value, present := fields["interactive"]
	if interactive && (!present || string(value) != "true") {
		t.Fatalf("canonical interactive request was omitted: %s", data)
	}
	if !interactive && present {
		t.Fatalf("legacy false execution JSON gained an interactive field: %s", data)
	}
}

func assertRecordedCurrentExecution(t *testing.T, execution *currentview.CurrentExecutionObservation, effective effectivepolicy.EffectiveConfig) {
	t.Helper()
	if execution == nil || execution.Permission != "read-only" || execution.PermissionIntent == nil {
		t.Fatalf("stored execution missing: %+v", execution)
	}
	if execution.PermissionIntent.Policy != "gateway-v2" || execution.PermissionIntent.Requested != "read-only" || !reflect.DeepEqual(execution.EffectiveConfig, effective) {
		t.Fatalf("stored permission/effective facts were recomputed: %+v", execution)
	}
}

// Record-only fixture: public Native writers validate canonical closure; no
// provider or native worker process is launched by this helper.
func recordClosedCurrentLifetime(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	lifetimefixture.RecordRecoverableLifetime(t, td, "current-observation-test-boot")
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	worker, err := td.ReadLifetimeWorkerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(worker)
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 1
	_, err = td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{WorkerSHA256: taskdigest.ComputeSHA256(data), ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &exitCode})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted)
	if err != nil {
		t.Fatal(err)
	}
}
