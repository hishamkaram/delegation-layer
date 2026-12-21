package predicate

import (
	"errors"
	"io"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

type recoveryTestInterpreter struct {
	ref    predicateref.PredicateRef
	target predicateref.PredicateRef
	accept func(predicateref.PredicateRef) bool
}

func (i recoveryTestInterpreter) Reference() predicateref.PredicateRef { return i.ref }
func (i recoveryTestInterpreter) Evaluate(Input, Evidence, io.Writer) (taskinterpretation.Interpretation, error) {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "test"}, nil
}
func (i recoveryTestInterpreter) Target() predicateref.PredicateRef { return i.target }
func (i recoveryTestInterpreter) CanRecover(source predicateref.PredicateRef) bool {
	return i.accept == nil || i.accept(source)
}

func (i recoveryTestInterpreter) Recover(Input, Evidence, io.Writer) (taskinterpretation.Interpretation, error) {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "test"}, nil
}

func recoveryTestRef(adapter, version string) predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: adapter, Mode: "read-only", Version: version, SHA256: taskdigest.ComputeSHA256([]byte(adapter + version))}
}

func TestRegistryResolvesOneRecoveryTargetIndependentOfRegistrationOrder(t *testing.T) {
	source := predicateref.FixturePredicateRef()
	target := recoveryTestRef("codex:exec", "current")
	candidate := recoveryTestInterpreter{ref: target, target: target, accept: func(ref predicateref.PredicateRef) bool { return ref.Equal(source) }}
	unrelatedRef := recoveryTestRef("claude:print", "unrelated")
	unrelated := recoveryTestInterpreter{ref: unrelatedRef, target: unrelatedRef, accept: func(predicateref.PredicateRef) bool { return false }}
	first, err := New(candidate, unrelated)
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(unrelated, candidate)
	if err != nil {
		t.Fatal(err)
	}
	for _, registry := range []Registry{first, second} {
		got, resolveErr := registry.ResolveRecovery(source)
		if resolveErr != nil || got == nil || !got.Target().Equal(target) {
			t.Fatalf("recovery target=%v err=%v", got, resolveErr)
		}
	}
}

func TestRegistryRefusesUnsupportedAmbiguousAndSelfRecovery(t *testing.T) {
	source := predicateref.FixturePredicateRef()
	unsupported, err := New(recoveryTestInterpreter{ref: recoveryTestRef("codex:exec", "unsupported"), target: recoveryTestRef("codex:exec", "unsupported"), accept: func(predicateref.PredicateRef) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = unsupported.ResolveRecovery(source); !errors.Is(err, ErrRecoveryUnsupported) {
		t.Fatalf("unsupported recovery error=%v", err)
	}

	firstRef := recoveryTestRef("codex:exec", "one")
	secondRef := recoveryTestRef("claude:print", "two")
	ambiguous, err := New(
		recoveryTestInterpreter{ref: firstRef, target: firstRef},
		recoveryTestInterpreter{ref: secondRef, target: secondRef},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ambiguous.ResolveRecovery(source); !errors.Is(err, ErrRecoveryAmbiguous) {
		t.Fatalf("ambiguous recovery error=%v", err)
	}

	selfRef := source
	self, err := New(recoveryTestInterpreter{ref: selfRef, target: source, accept: func(ref predicateref.PredicateRef) bool { return ref.Equal(source) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = self.ResolveRecovery(source); !errors.Is(err, ErrRecoveryUnsupported) {
		t.Fatalf("self/source recovery error=%v", err)
	}
}

func TestRegistryRejectsUnregisteredRecoveryTarget(t *testing.T) {
	ref := recoveryTestRef("codex:exec", "registered")
	target := recoveryTestRef("codex:exec", "unregistered")
	if _, err := New(recoveryTestInterpreter{ref: ref, target: target}); err == nil {
		t.Fatal("unregistered recovery target accepted")
	}
}
