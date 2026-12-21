package connectorrequest_test

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

type connectorOutputUsageInterpreter struct{ model string }

func (connectorOutputUsageInterpreter) Reference() predicateref.PredicateRef {
	return predicateref.FixturePredicateRef()
}

func (p connectorOutputUsageInterpreter) Evaluate(input predicate.Input, raw predicate.Evidence, output io.Writer) (taskinterpretation.Interpretation, error) {
	result, err := predicate.FixtureV1().Evaluate(input, raw, output)
	result.Usage = []taskusage.UsageMetadata{{Scope: taskusage.UsageScopeTask, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityReported, Model: &p.model}}
	return result, err
}

func TestConnectorOutputNearRecordLimitGuardedCollect(t *testing.T) {
	for _, binding := range []string{"", "opaque-bound-origin"} {
		t.Run(binding, func(t *testing.T) { requireConnectorOutputNearLimit(t, binding) })
	}
}

func requireConnectorOutputNearLimit(t *testing.T, binding string) {
	t.Helper()
	f := connectorOutputFixture(t, binding)
	deps := connectorDependencies()
	model := sealConnectorOutputNearLimit(t, f, &deps)
	encoded, err := controlrecord.MarshalCanonical(f.Origin)
	if err != nil {
		t.Fatal(err)
	}
	deps.Input = bytes.NewReader(encoded)
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{
		"collect", f.Request.TaskID, "--root", f.Store.Root, "--expected-root", f.RootToken,
		"--expected-project", f.ProjectToken, "--expected-origin", "-", "--json",
	}, &stdout, &stderr, deps)
	stored, err := os.ReadFile(filepath.Join(f.Task.Dir, "outcome.json"))
	if err != nil || len(stored) != controlrecord.MaxControlRecordSize-1 {
		t.Fatalf("fixture did not create the legal near-limit outcome: bytes=%d err=%v", len(stored), err)
	}
	var outcome taskoutcome.OutcomeRecord
	if err = controlrecord.DecodeStrict(stored, &outcome); err != nil {
		t.Fatal(err)
	}
	if err = taskoutcome.ValidateOutcomeRecord(&outcome); err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatalf("guarded collect could not present a valid near-limit outcome: exit=%d bytes=%d stderr=%q", code, stdout.Len(), &stderr)
	}
	var response controlresponse.Envelope
	if err = json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Publication != "committed" || !reflect.DeepEqual(response.Outcome, &outcome) || *response.Outcome.Usage[0].Model != model {
		t.Fatal("guarded collect changed the canonical outcome or usage model")
	}
	// Collection naturally sets this duplicate auxiliary digest. Only binding
	// presentation removes it; the complete canonical Outcome above is retained.
	requireConnectorAuxiliaryDigest(t, binding != "", response.EvidenceSHA256, outcome.EvidenceSHA256)
	control, code := f.Public(t, withDependencies(deps), "resolve", f.Request.TaskID)
	if code != 0 || !reflect.DeepEqual(control.Outcome, &outcome) || control.Connector == nil || control.Connector.Receipt == nil {
		t.Fatal("guarded control lost the near-limit outcome or Native receipt")
	}
}

func requireConnectorAuxiliaryDigest(t *testing.T, bound bool, actual, canonical string) {
	t.Helper()
	if bound {
		if actual != "" {
			t.Fatal("bound public collect did not apply the validated-Origin projection")
		}
		return
	}
	if actual != canonical {
		t.Fatal("legacy public collect lost its auxiliary evidence digest")
	}
}

func connectorOutputFixture(t *testing.T, binding string) *connectorfixture.State {
	t.Helper()
	f := connectorfixture.Open(t)
	if binding == "" {
		return f
	}
	request, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID, meta.TaskID = strings.Repeat("e", 32), strings.Repeat("e", 32)
	f.Origin.Binding = binding
	request.Origin = f.Origin.Clone()
	td, err := f.Store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	f.Task, f.Request = td, request
	return f
}

func sealConnectorOutputNearLimit(t *testing.T, f *connectorfixture.State, deps *app.Dependencies) string {
	t.Helper()
	_, _, spec, meta, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	model := ""
	shape := taskoutcome.OutcomeRecord{
		SchemaVersion: task.SchemaVersion, RootID: f.Request.RootID, TaskID: f.Request.TaskID,
		SpecSHA256: spec, MetaSHA256: meta, Verdict: task.VerdictCommitted, EvidenceSHA256: strings.Repeat("a", 64),
		Predicate: predicateref.FixturePredicateRef(), Payload: taskpayload.PayloadDescriptor{Basename: "result.txt", Length: 6, SHA256: taskdigest.ComputeSHA256([]byte("answer"))},
		Usage: []taskusage.UsageMetadata{{Scope: taskusage.UsageScopeTask, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityReported, Model: &model}},
	}
	encoded, err := controlrecord.MarshalCanonical(shape)
	if err != nil {
		t.Fatal(err)
	}
	model = strings.Repeat("m", controlrecord.MaxControlRecordSize-1-len(encoded))
	registry, err := predicate.New(connectorOutputUsageInterpreter{model: model})
	if err != nil {
		t.Fatal(err)
	}
	deps.PredicateRegistry = func() predicate.Registry { return registry }
	permit, err := f.Task.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	for _, operation := range []func() error{permit.Consume, func() error { return f.Task.RecordStarted(0) }, func() error { return f.Task.WriteRawFiles("answer", "") }} {
		if err = operation(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = f.Task.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	return model
}

func TestConnectorOutputBoundLogsKeepValidatedReadDescriptors(t *testing.T) {
	f := connectorOutputFixture(t, "opaque-bound-origin")
	connectorfixture.Commit(t, f.Task, "exact bound log bytes")
	response, code := f.Public(t, invoke, "logs", f.Request.TaskID)
	if code != 0 || response.TaskRead == nil || response.TaskRead.Operation != taskread.Logs || response.TaskRead.Logs == nil {
		t.Fatalf("bound log command lost its typed read family: %+v exit=%d", response, code)
	}
	if len(response.Raw) != 2 || !reflect.DeepEqual(response.Raw, *response.TaskRead.Logs) {
		t.Fatalf("bound log descriptors were trimmed or changed: %+v", response)
	}
}
