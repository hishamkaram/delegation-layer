package predicate

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	"github.com/hishamkaram/delegation-layer/internal/task/sealpredicate"
)

type testInterpreter struct{ ref predicateref.PredicateRef }

func (i testInterpreter) Reference() predicateref.PredicateRef { return i.ref }
func (testInterpreter) Evaluate(Input, Evidence, io.Writer) (taskinterpretation.Interpretation, error) {
	return taskinterpretation.Interpretation{}, nil
}

func TestRegistryUsesFullFrozenReference(t *testing.T) {
	ref := predicateref.FixturePredicateRef()
	r, err := New(FixtureV1())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Resolve(ref); err != nil {
		t.Fatal(err)
	}
	cases := []predicateref.PredicateRef{ref, ref, ref, ref}
	cases[0].Adapter = "codex"
	cases[1].Mode = "workspace-write"
	cases[2].Version = "2"
	cases[3].SHA256 = taskdigest.ComputeSHA256([]byte("other"))
	for _, candidate := range cases {
		if _, err = r.Resolve(candidate); !errors.Is(err, task.ErrIncompatiblePredicate) {
			t.Fatalf("accepted mismatched reference: %+v %v", candidate, err)
		}
	}
	if _, err = New(FixtureV1(), FixtureV1()); err == nil {
		t.Fatal("duplicate registry reference")
	}
	if _, err = New(nil); err == nil {
		t.Fatal("nil interpreter accepted")
	}
	var typedNil *testInterpreter
	if _, err = New(typedNil); err == nil {
		t.Fatal("typed-nil interpreter accepted")
	}
	empty, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = empty.Resolve(ref); !errors.Is(err, task.ErrIncompatiblePredicate) {
		t.Fatal(err)
	}
}

type rawEvidence map[Stream]string

func (r rawEvidence) Read(s Stream, consume func(io.Reader) error) error {
	return consume(bytes.NewBufferString(r[s]))
}

func TestFixtureV1BridgePreservesContract(t *testing.T) {
	ref := predicateref.FixturePredicateRef()
	for _, content := range []string{"hello\n", " \t\n", ""} {
		raw := []rawmanifest.RawManifestEntry{{Path: "raw/stderr", SHA256: taskdigest.ComputeSHA256(nil)}, {Path: "raw/stdout", Size: int64(len(content)), SHA256: taskdigest.ComputeSHA256([]byte(content))}}
		data, err := controlrecord.MarshalCanonical(raw)
		if err != nil {
			t.Fatal(err)
		}
		seal := exitrecord.ProviderExitRecord{SchemaVersion: task.SchemaVersion, RootID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", TaskID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", SpecSHA256: taskdigest.ComputeSHA256([]byte("spec")), MetaSHA256: taskdigest.ComputeSHA256([]byte("meta")), InvocationState: exitrecord.InvocationStarted, Predicate: ref, RawManifest: raw, ManifestSHA256: taskdigest.ComputeSHA256(data), ClosedAt: "2026-09-13T00:00:00Z"}
		want, err := sealpredicate.EvaluateRegisteredPredicate(ref, &seal)
		if err != nil {
			t.Fatal(err)
		}
		var answer bytes.Buffer
		got, err := FixtureV1().Evaluate(Input{Seal: seal}, rawEvidence{Stdout: content}, &answer)
		if err != nil {
			t.Fatal(err)
		}
		if got.Verdict != want.Verdict || got.Refusal != string(want.PayloadContent) {
			t.Fatalf("v1 decision changed: %+v %+v", got, want)
		}
		if want.RawPath != "" && answer.String() != content {
			t.Fatal("v1 answer bytes changed")
		}
	}
}

func TestFixtureV1BridgePreservesRefusalPrecedence(t *testing.T) {
	tests := []struct {
		name, invocationState, errorText string
		exitCode                         int
		stdout                           string
		want                             string
	}{
		{name: "start failure wins", invocationState: exitrecord.InvocationStartFailed, exitCode: 7, errorText: "start failed", stdout: "answer", want: "start_failed: start failed"},
		{name: "capture error wins", invocationState: exitrecord.InvocationStarted, exitCode: 0, errorText: "capture failed", stdout: "answer", want: "capture_error: capture failed"},
		{name: "nonzero exit", invocationState: exitrecord.InvocationStarted, exitCode: 7, stdout: "answer", want: "provider_exit: 7"},
		{name: "empty answer", invocationState: exitrecord.InvocationStarted, exitCode: 0, stdout: "", want: "empty_answer"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ref := predicateref.FixturePredicateRef()
			raw := []rawmanifest.RawManifestEntry{{Path: "raw/stderr", SHA256: taskdigest.ComputeSHA256(nil)}, {Path: "raw/stdout", Size: int64(len(test.stdout)), SHA256: taskdigest.ComputeSHA256([]byte(test.stdout))}}
			data, err := controlrecord.MarshalCanonical(raw)
			if err != nil {
				t.Fatal(err)
			}
			seal := exitrecord.ProviderExitRecord{SchemaVersion: task.SchemaVersion, RootID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", TaskID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", SpecSHA256: taskdigest.ComputeSHA256([]byte("spec")), MetaSHA256: taskdigest.ComputeSHA256([]byte("meta")), InvocationState: test.invocationState, ExitCode: test.exitCode, Error: test.errorText, Predicate: ref, RawManifest: raw, ManifestSHA256: taskdigest.ComputeSHA256(data), ClosedAt: "2026-09-13T00:00:00Z"}
			var answer bytes.Buffer
			got, err := FixtureV1().Evaluate(Input{Seal: seal}, rawEvidence{Stdout: test.stdout}, &answer)
			if err != nil {
				t.Fatal(err)
			}
			if got.Verdict != task.VerdictRejected || got.Refusal != test.want || answer.Len() != 0 {
				t.Fatalf("bridge changed refusal precedence: %+v answer=%q", got, answer.String())
			}
		})
	}
}
