// Package scriptfixture runs an interactive task against a scripted provider
// through the real runner, pipe, journal, and publication.
package scriptfixture

import (
	"errors"
	"io"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Brief is the initial input every scripted provider receives.
const Brief = "the brief"

// budget outlasts the wait for a session that never accepts a message, so that
// the wait reports it first.
const budget = 2 * hanglimit.Duration

// Launch is the provider process of one task and its protocol.
type Launch struct {
	Plan        execution.Plan
	Interaction func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error)
}

// Played is what the task recorded. Session is nil when none was observed.
type Played struct {
	Result     outcome.Result
	Answer     string
	Deliveries []taskinteraction.InteractionDelivery
	Session    *providerref.ProviderRefRecord
}

// Play completes request, whose provider, mode, options and prior session the
// caller chose, launches it, and sends messages once the session accepts them.
func Play(t *testing.T, interpreters []predicate.Interpreter, request taskspec.TaskRecord, launch func(taskspec.TaskRecord) Launch, messages ...taskinteraction.InteractionMessage) Played {
	t.Helper()
	registry, err := predicate.New(interpreters...)
	require(t, err)
	store, err := taskdir.InitStoreWithPredicates(filepath.Join(t.TempDir(), "state"), registry)
	require(t, err)
	t.Cleanup(func() { require(t, store.Close()) })
	request.CanonicalCwd, err = filepath.EvalSymlinks(t.TempDir())
	require(t, err)
	request.SchemaVersion, request.RootID = task.SchemaVersion, store.RootID
	request.RequestedConfig.Interactive, request.RequestedConfig.Budget, request.BudgetNanos = true, budget.String(), int64(budget)
	request.BriefSHA256, request.BriefLength = taskdigest.ComputeSHA256([]byte(Brief)), int64(len(Brief))
	launched := launch(request)
	td, err := store.CreateTask(request.TaskID, &request, []byte(Brief), metadata(request, launched.Plan))
	require(t, err)
	t.Cleanup(func() { require(t, td.Close()) })
	permit, err := td.PrepareStart(0)
	require(t, err)
	t.Cleanup(func() { require(t, permit.Release()) })
	protocol, err := launched.Interaction(tasksession.SessionExpectation{Required: true, ID: request.PriorSession.ConversationID}, td.RecordProviderIdentity)
	require(t, err)
	submitted, ended := make(chan error, 1), make(chan struct{})
	go func() { submitted <- submitWhenReady(td, messages, ended) }()
	result := execution.Run(td, permit, launched.Plan, execution.Options{Interaction: protocol})
	close(ended)
	require(t, <-submitted)
	return recorded(t, td, result)
}

func metadata(request taskspec.TaskRecord, plan execution.Plan) *taskmeta.MetaRecord {
	return &taskmeta.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: request.RootID, TaskID: request.TaskID, RequestedConfig: request.RequestedConfig,
		EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("scripted"))},
		Containment:     "fixture-only", Approval: "never", ProviderExecutable: plan.Executable, ProviderVersion: "fixture",
		PublisherBuild: "test", PublisherVersion: "test", Predicate: plan.Predicate,
		SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: "/fake/pueue.yml", ConfigDigest: taskdigest.ComputeSHA256([]byte("fixture")), Endpoint: "/fake/socket", ObservedVersion: "fixture"},
		CreatedAt:        time.Now().UTC().Format(time.RFC3339Nano),
	}
}

// submitWhenReady sends each message once the session accepts it; a reply waits
// for its question. The wait ends with the task.
func submitWhenReady(td *taskdir.TaskDir, messages []taskinteraction.InteractionMessage, ended <-chan struct{}) error {
	stuck := time.After(hanglimit.Duration)
	for _, message := range messages {
		for !accepts(td, message) {
			select {
			case <-ended:
				return errors.New("the task ended before it accepted a " + message.Kind)
			case <-stuck:
				return errors.New("the session never became ready for a " + message.Kind)
			case <-time.After(20 * time.Millisecond):
			}
		}
		if _, err := td.SubmitInteraction(message); err != nil {
			return err
		}
	}
	return nil
}

func accepts(td *taskdir.TaskDir, message taskinteraction.InteractionMessage) bool {
	state, err := td.InteractionState()
	if err != nil || state.TurnID == "" {
		return false
	}
	return message.RequestID == "" || slices.ContainsFunc(state.PendingRequests, func(request taskinteraction.InteractionRequest) bool {
		return request.ID == message.RequestID
	})
}

func recorded(t *testing.T, td *taskdir.TaskDir, result outcome.Result) Played {
	t.Helper()
	state, err := td.InteractionState()
	require(t, err)
	session, absent, err := td.ReadProviderIdentityPresence()
	if !absent {
		require(t, err)
	}
	played := Played{Result: result, Deliveries: state.Deliveries, Session: session}
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictCommitted {
		return played
	}
	reader, err := td.OpenPayload(result.Outcome)
	require(t, err)
	answer, err := io.ReadAll(reader)
	require(t, errors.Join(err, reader.Close()))
	played.Answer = string(answer)
	return played
}

func require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
