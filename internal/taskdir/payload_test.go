package taskdir

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/predicatefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

const probeConversation = "saved-conversation"

// inputProbe records a snapshot of every Input it receives, then mutates the
// nested review target it was handed the way a careless adapter could. Registered as the
// rejecting source it drives publication; registered as the recovery target it
// drives offline recheck.
type inputProbe struct {
	ref      predicateref.PredicateRef
	recovers bool
	inputs   []predicate.Input
}

func (p *inputProbe) Reference() predicateref.PredicateRef { return p.ref }
func (p *inputProbe) Target() predicateref.PredicateRef    { return p.ref }
func (p *inputProbe) CanRecover(predicateref.PredicateRef) bool {
	return p.recovers
}

func (p *inputProbe) observe(input predicate.Input) {
	received := input
	if target := input.RequestedConfig.ReviewTarget; target != nil {
		snapshot := *target
		received.RequestedConfig.ReviewTarget = &snapshot
	}
	p.inputs = append(p.inputs, received)
	if target := input.RequestedConfig.ReviewTarget; target != nil {
		target.Kind = reviewtarget.ReviewTargetCommit
		target.Value = "mutated-by-interpreter"
	}
}

func (p *inputProbe) Evaluate(input predicate.Input, _ predicate.Evidence, _ io.Writer) (taskinterpretation.Interpretation, error) {
	p.observe(input)
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "probe refusal"}, nil
}

func (p *inputProbe) Recover(input predicate.Input, _ predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	p.observe(input)
	_, err := io.WriteString(out, "recovered")
	return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted}, err
}

type probedTask struct {
	td       *TaskDir
	source   *inputProbe
	recovery *inputProbe
	request  *taskspec.TaskRecord
}

// sealedProbeTask creates a real sealed task whose immutable request carries
// config. A non-empty conversation makes it a continuation with a recorded
// provider identity.
func sealedProbeTask(t *testing.T, config taskrequest.TaskConfig, conversation string) probedTask {
	t.Helper()
	source := &inputProbe{ref: predicatefixture.Source()}
	recovery := &inputProbe{ref: predicatefixture.Recovery("codex:exec", "recovery-v1"), recovers: true}
	registry, err := predicate.New(source, recovery)
	testassert.Must(t, err)
	store, err := InitStoreWithPredicates(filepath.Join(t.TempDir(), "state"), registry)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, store.Close()) })
	req, meta, brief := taskfixture.Input(t, store.RootID)
	req.RequestedConfig = config
	meta.RequestedConfig = config
	meta.Predicate = source.ref
	if conversation != "" {
		predecessor, idErr := randomid.NewTaskID()
		testassert.Must(t, idErr)
		req.PriorSession = &taskspec.PriorSession{Provider: req.Provider, ConversationID: conversation, PredecessorTaskID: predecessor}
	}
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	if conversation != "" {
		testassert.Must(t, td.ClaimSession(req.Provider, conversation))
	}
	permit := executionfixture.Consume(t, td.PrepareStart)
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	if conversation != "" {
		testassert.Must(t, td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: req.Provider, ConversationID: conversation}))
	}
	testassert.Must(t, td.RecordStarted(1))
	if config.Interactive {
		testassert.Must(t, td.BeginInteraction())
		testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "ready", TurnID: "turn-1", Capabilities: &taskinteraction.InteractionCapabilities{Steering: true}}))
		testassert.Must(t, td.SealInteraction())
	}
	testassert.Must(t, td.WriteRawFiles("source raw", "source stderr"))
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", source.ref)
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	return probedTask{td: td, source: source, recovery: recovery, request: req}
}

func requireRequestedConfig(t *testing.T, got, want taskrequest.TaskConfig) {
	t.Helper()
	gotTarget, wantTarget := got.ReviewTarget, want.ReviewTarget
	got.ReviewTarget, want.ReviewTarget = nil, nil
	if got != want {
		t.Fatalf("requested config scalars = %+v, want %+v", got, want)
	}
	if (gotTarget == nil) != (wantTarget == nil) || (wantTarget != nil && *gotTarget != *wantTarget) {
		t.Fatalf("review target = %+v, want %+v", gotTarget, wantTarget)
	}
}

func requireSealAndSessions(t *testing.T, name string, input predicate.Input, probed probedTask, conversation string) {
	t.Helper()
	if !input.Seal.Predicate.Equal(probed.source.ref) || len(input.Seal.RawManifest) == 0 {
		t.Fatalf("%s seal changed: %+v", name, input.Seal)
	}
	if conversation == "" {
		if input.ExpectedSession != (tasksession.SessionExpectation{}) || input.RecordedSession != nil {
			t.Fatalf("%s invented session context: %+v %+v", name, input.ExpectedSession, input.RecordedSession)
		}
		return
	}
	if input.ExpectedSession != (tasksession.SessionExpectation{Required: true, ID: conversation}) {
		t.Fatalf("%s expected session = %+v", name, input.ExpectedSession)
	}
	if input.RecordedSession == nil || *input.RecordedSession != (tasksession.SessionIdentity{Provider: probed.request.Provider, ConversationID: conversation}) {
		t.Fatalf("%s recorded session = %+v", name, input.RecordedSession)
	}
}

func TestInterpretersReceiveRequestedConfigFromPreparedRequest(t *testing.T) {
	supplied := taskrequest.TaskConfig{
		Interactive:   true,
		Model:         "probe-model",
		Effort:        "high",
		Permission:    "read-only",
		Budget:        "1m0s",
		NativeTimeout: "30s",
		ReviewTarget:  &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase, Value: "main"},
	}
	defaults := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	for _, tc := range []struct {
		name         string
		config       taskrequest.TaskConfig
		conversation string
	}{
		{name: "every supplied field on a continuation", config: supplied, conversation: probeConversation},
		{name: "defaults without a continuation", config: defaults},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probed := sealedProbeTask(t, tc.config, tc.conversation)
			storedRequest := testfiles.Read(t, filepath.Join(probed.td.Dir, "task.json"))

			outcome, cleanup, err := probed.td.Collect(probed.source.ref)
			testassert.Must(t, cleanup)
			testassert.Must(t, err)
			if outcome == nil || outcome.Verdict != task.VerdictRejected {
				t.Fatalf("source outcome = %+v", outcome)
			}
			if _, err = probed.td.Recheck(probed.recovery); err != nil {
				t.Fatal(err)
			}
			if len(probed.source.inputs) != 1 || len(probed.recovery.inputs) != 1 {
				t.Fatalf("interpreter calls: publication=%d recheck=%d", len(probed.source.inputs), len(probed.recovery.inputs))
			}
			published, rechecked := probed.source.inputs[0], probed.recovery.inputs[0]

			requireRequestedConfig(t, published.RequestedConfig, tc.config)
			requireRequestedConfig(t, rechecked.RequestedConfig, tc.config)
			requireSealAndSessions(t, "publication", published, probed, tc.conversation)
			requireSealAndSessions(t, "recheck", rechecked, probed, tc.conversation)
			if string(testfiles.Read(t, filepath.Join(probed.td.Dir, "task.json"))) != string(storedRequest) {
				t.Fatal("interpreter mutation reached the stored request")
			}
		})
	}
}

func TestMalformedPreparedRequestRefusesBeforeInterpreters(t *testing.T) {
	config := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s", Model: "probe-model"}
	tamper := func(t *testing.T, probed probedTask) {
		t.Helper()
		requestPath := filepath.Join(probed.td.Dir, "task.json")
		testfiles.Write(t, requestPath, append(testfiles.Read(t, requestPath), '\n'))
	}
	t.Run("publication", func(t *testing.T) {
		probed := sealedProbeTask(t, config, "")
		tamper(t, probed)
		outcome, cleanup, err := probed.td.Collect(probed.source.ref)
		testassert.Must(t, cleanup)
		if err == nil || outcome != nil {
			t.Fatalf("collect accepted a request that no longer matches its hash: %+v %v", outcome, err)
		}
		if len(probed.source.inputs) != 0 {
			t.Fatal("publication interpreter reached with an unverified request")
		}
		testfiles.RequireAbsent(t, filepath.Join(probed.td.Dir, "outcome.json"))
	})
	t.Run("recheck", func(t *testing.T) {
		probed := sealedProbeTask(t, config, "")
		outcome, cleanup, err := probed.td.Collect(probed.source.ref)
		testassert.Must(t, cleanup)
		testassert.Must(t, err)
		if outcome == nil || outcome.Verdict != task.VerdictRejected {
			t.Fatalf("source outcome = %+v", outcome)
		}
		tamper(t, probed)
		if _, err = probed.td.Recheck(probed.recovery); err == nil {
			t.Fatal("recheck accepted a request that no longer matches its hash")
		}
		if len(probed.recovery.inputs) != 0 {
			t.Fatal("recovery interpreter reached with an unverified request")
		}
	})
}

func TestProviderAccountingPublicationReplayAndCopy(t *testing.T) {
	for _, verdict := range []string{task.VerdictCommitted, task.VerdictRejected} {
		t.Run(verdict, func(t *testing.T) {
			runProviderAccountingCase(t, verdict)
		})
	}
}

func runProviderAccountingCase(t *testing.T, verdict string) {
	t.Helper()
	input, output, thinking, duration := int64(0), int64(25), int64(13), "1.250"
	usage := []taskusage.UsageMetadata{{
		Scope:           taskusage.UsageScopeConversationCumulative,
		Source:          taskusage.UsageSourceProviderEnvelope,
		Reliability:     taskusage.UsageReliabilityReported,
		InputTokens:     &input,
		OutputTokens:    &output,
		ThinkingTokens:  &thinking,
		DurationSeconds: &duration,
	}}
	if verdict == task.VerdictRejected {
		usage[0].Reliability = taskusage.UsageReliabilityUnreliable
	}
	fn := func(in predicate.Input, evidence predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
		result, err := streamInterpreter(in, evidence, out)
		result.Verdict = verdict
		result.Usage = usage
		if verdict == task.VerdictRejected {
			result.Refusal = "incomplete-output"
		}
		return result, err
	}
	_, td := interpreterTask(t, fn, "answer")
	winner := collectInterpreter(t, td)
	assertPublishedAccounting(t, winner, verdict, duration)
	original := testfiles.Read(t, filepath.Join(td.Dir, "outcome.json"))
	*usage[0].InputTokens = 99
	*usage[0].ThinkingTokens = 101
	usage[0].Scope = taskusage.UsageScopeTask
	assertPublishedAccountingUnchanged(t, winner, verdict, duration)
	recollected := collectInterpreter(t, td)
	if !taskoutcome.CompareOutcomes(winner, recollected) || !bytes.Equal(original, testfiles.Read(t, filepath.Join(td.Dir, "outcome.json"))) {
		t.Fatal("recollection changed immutable accounting or outcome bytes")
	}
	var saved taskoutcome.OutcomeRecord
	if err := controlrecord.DecodeStrict(original, &saved); err != nil {
		t.Fatal(err)
	}
	if !taskoutcome.CompareOutcomes(winner, &saved) {
		t.Fatal("persisted accounting differs from returned winner")
	}
}

func assertPublishedAccounting(t *testing.T, outcome *taskoutcome.OutcomeRecord, verdict, duration string) {
	t.Helper()
	if len(outcome.Usage) != 1 {
		t.Fatal("published accounting scope count changed")
	}
	usage := outcome.Usage[0]
	assertUsageCounter(t, "input", usage.InputTokens, 0)
	assertUsageCounter(t, "output", usage.OutputTokens, 25)
	assertUsageCounter(t, "thinking", usage.ThinkingTokens, 13)
	if usage.DurationSeconds == nil || *usage.DurationSeconds != duration {
		t.Fatal("published duration changed")
	}
	if verdict == task.VerdictRejected && usage.Reliability != taskusage.UsageReliabilityUnreliable {
		t.Fatal("rejected accounting reliability changed")
	}
}

func assertPublishedAccountingUnchanged(t *testing.T, outcome *taskoutcome.OutcomeRecord, verdict, duration string) {
	t.Helper()
	assertPublishedAccounting(t, outcome, verdict, duration)
	if *outcome.Usage[0].InputTokens != 0 || *outcome.Usage[0].ThinkingTokens != 13 || outcome.Usage[0].Scope != taskusage.UsageScopeConversationCumulative {
		t.Fatal("interpreter retained mutable outcome accounting")
	}
}

func assertUsageCounter(t *testing.T, name string, value *int64, expected int64) {
	t.Helper()
	if value == nil || *value != expected {
		t.Fatalf("published %s counter changed: got %v, want %d", name, value, expected)
	}
}

func TestProviderAccountingRetainsSeparateScopesAndReset(t *testing.T) {
	cumulative, reset, mainAgent, wholeTree := int64(120), int64(3), int64(9), int64(15)
	usage := []taskusage.UsageMetadata{
		{Scope: taskusage.UsageScopeConversationCumulative, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityReported, TotalTokens: &cumulative},
		{Scope: taskusage.UsageScopeConversationCumulative, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityReported, TotalTokens: &reset},
		{Scope: taskusage.UsageScopeMainAgent, Source: taskusage.UsageSourceProviderEvent, Reliability: taskusage.UsageReliabilityReported, TotalTokens: &mainAgent},
		{Scope: taskusage.UsageScopeWholeTree, Source: taskusage.UsageSourceProviderEvent, Reliability: taskusage.UsageReliabilityReported, TotalTokens: &wholeTree},
	}
	fn := func(in predicate.Input, evidence predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
		result, err := streamInterpreter(in, evidence, out)
		result.Usage = usage
		return result, err
	}
	_, td := interpreterTask(t, fn, "separate scopes")
	winner := collectInterpreter(t, td)
	if len(winner.Usage) != len(usage) {
		t.Fatalf("usage scope count changed: got %d", len(winner.Usage))
	}
	for i := range usage {
		if winner.Usage[i].Scope != usage[i].Scope || winner.Usage[i].TotalTokens == nil || *winner.Usage[i].TotalTokens != *usage[i].TotalTokens {
			t.Fatalf("usage scope %d was merged or changed: %+v", i, winner.Usage[i])
		}
	}
}

func TestInvalidProviderAccountingCannotPublish(t *testing.T) {
	fn := func(in predicate.Input, evidence predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
		result, err := streamInterpreter(in, evidence, out)
		result.Usage = []taskusage.UsageMetadata{{Scope: "made-up", Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityReported}}
		return result, err
	}
	_, td := interpreterTask(t, fn, "answer")
	result, cleanup, err := td.Collect(predicatefixture.Source())
	testassert.Must(t, cleanup)
	if result != nil || err == nil {
		t.Fatal("invalid provider accounting became a terminal result")
	}
	if errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("invalid accounting was misclassified as a storage invariant fault: %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "result.txt"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "publish.reject"))
}

func TestUnsafeExistingPayload(t *testing.T) {
	for _, content := range []string{"answer", "answer and much longer target"} {
		t.Run(content, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "answer")
			target := filepath.Join(t.TempDir(), "answer")
			testfiles.Write(t, target, []byte(content))
			testassert.Must(t, os.Symlink(target, filepath.Join(td.Dir, "result.txt")))
			out, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef())
			testassert.Must(t, cleanupErr)
			if err == nil || out != nil {
				t.Fatalf("unsafe payload accepted %v", err)
			}
			testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
		})
	}
}

func TestStreamLargePayload(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	p := executionfixture.Consume(t, td.PrepareStart)
	input := bytes.Repeat([]byte("long raw payload\n"), 100000)
	testassert.Must(t, td.WriteRawFrom(bytes.NewReader(input), nil))
	_, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, p.Release())
	out := executionfixture.Collect(t, td.Collect)
	r, err := td.OpenPayload(out)
	testassert.Must(t, err)
	actual, err := io.ReadAll(r)
	testassert.Must(t, err)
	testassert.Must(t, r.Close())
	if !bytes.Equal(input, actual) {
		t.Fatal("stream payload changed")
	}
}
