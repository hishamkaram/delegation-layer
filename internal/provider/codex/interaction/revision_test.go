package interaction_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxinteraction "github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

var interactionModes = []string{cxcontract.Mode, cxcontract.WorkspaceWriteMode}

// Frozen digests of the shipped interactive predicates. They pin the exact
// contract bytes so a later edit to a historical contract cannot go unnoticed.
var frozenInteractionDigests = map[string]map[string]string{
	"interactive-v1": {
		cxcontract.Mode:               "8df1a1a8899214f44ca2aa2ecaed4fd186c3734de7da4934f1e2b28c090eab1b",
		cxcontract.WorkspaceWriteMode: "884ca92f866255625e9e689c51bad2d6f23ea3fa47c919566f547b2b15eeb5b8",
	},
	"interactive-v2": {
		cxcontract.Mode:               "3c35dd1876911b593a7cf677f59bad9eebfc9f17372503d1f3f6fe815f8a7e42",
		cxcontract.WorkspaceWriteMode: "48307e62a0b5e26cb916b263100f035db4a79f4ea2c814f7bd2493a59a5dfda2",
	},
}

func TestShippedInteractivePredicatesAreFrozen(t *testing.T) {
	for _, mode := range interactionModes {
		for version, reference := range map[string]predicateref.PredicateRef{
			"interactive-v1": cxinteraction.HistoricalReference(mode),
			"interactive-v2": cxinteraction.StrictReference(mode),
		} {
			if reference.Version != version || reference.SHA256 != frozenInteractionDigests[version][mode] {
				t.Fatalf("%s %s reference changed: %+v", version, mode, reference)
			}
		}
	}
}

func TestSuccessorInteractivePredicateIsDistinctAndBindsItsContract(t *testing.T) {
	if !strings.HasSuffix(cxinteraction.CurrentContract, "\n") {
		t.Fatal("current contract is not canonical")
	}
	for _, mode := range interactionModes {
		current := cxinteraction.CurrentReference(mode)
		if current.Version != "interactive-v3" || current.Adapter != cxcontract.Provider || current.Mode != mode {
			t.Fatalf("current reference=%+v", current)
		}
		if current.SHA256 != taskdigest.ComputeSHA256([]byte(cxinteraction.CurrentContract+mode+"\n")) {
			t.Fatalf("current digest does not cover canonical contract bytes: %+v", current)
		}
		for _, frozen := range []predicateref.PredicateRef{cxinteraction.HistoricalReference(mode), cxinteraction.StrictReference(mode)} {
			if current.Equal(frozen) || current.SHA256 == frozen.SHA256 {
				t.Fatalf("current %+v collides with frozen %+v", current, frozen)
			}
		}
		if err := predicateref.ValidatePredicateRef(current); err != nil {
			t.Fatal(err)
		}
	}
	if cxinteraction.CurrentReference(cxcontract.Mode).SHA256 == cxinteraction.CurrentReference(cxcontract.WorkspaceWriteMode).SHA256 {
		t.Fatal("current predicate digest does not bind the mode")
	}
}

func TestRegistrationResolvesEveryInteractiveRevisionAndOneRecoveryPath(t *testing.T) {
	registry, err := predicate.New(codex.Registration().Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range interactionModes {
		for _, revision := range cxinteraction.Revisions() {
			resolved, resolveErr := registry.Resolve(revision.Reference(mode))
			if resolveErr != nil || !resolved.Reference().Equal(revision.Reference(mode)) {
				t.Fatalf("%s %d not registered: %v", mode, revision, resolveErr)
			}
		}
		for source, target := range map[predicateref.PredicateRef]predicateref.PredicateRef{
			cxinteraction.HistoricalReference(mode): cxinteraction.StrictReference(mode),
			cxinteraction.StrictReference(mode):     cxinteraction.CurrentReference(mode),
		} {
			recovery, recoverErr := registry.ResolveRecovery(source)
			if recoverErr != nil || !recovery.Target().Equal(target) {
				t.Fatalf("%s recovery of %+v = %v, %v", mode, source, recovery, recoverErr)
			}
		}
		if _, recoverErr := registry.ResolveRecovery(cxinteraction.CurrentReference(mode)); !errors.Is(recoverErr, predicate.ErrRecoveryUnsupported) {
			t.Fatalf("current predicate has a recovery source: %v", recoverErr)
		}
	}
}

func TestRecoveryAssessesSealedStrictTraceWithoutChangingTheSeal(t *testing.T) {
	trace := joinTrace(nativeSetupTrace(), standardTurnTrace())
	stdout := []byte(strings.Join(trace, "\n") + "\n")
	seal := cxfixture.Seal(stdout, nil)
	seal.Predicate = cxinteraction.StrictReference(cxcontract.Mode)
	sealed := seal

	strict, _ := traceRun{revision: cxinteraction.Strict, lines: trace}.evaluate(t)
	if strict.Verdict != task.VerdictRejected {
		t.Fatalf("frozen strict replay changed: %+v", strict)
	}
	recoverer, ok := cxinteraction.NewInterpreter(cxcontract.Mode).(predicate.RecoveryInterpreter)
	if !ok || !recoverer.CanRecover(seal.Predicate) || !recoverer.Target().Equal(cxinteraction.CurrentReference(cxcontract.Mode)) {
		t.Fatal("current interpreter does not declare interactive-v2 recovery")
	}
	var answer bytes.Buffer
	result, err := recoverer.Recover(predicate.Input{Seal: seal}, &cxfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil || result.Verdict != task.VerdictCommitted || answer.String() != traceAnswer {
		t.Fatalf("recovered result=%+v answer=%q err=%v", result, answer.String(), err)
	}
	if !reflect.DeepEqual(seal, sealed) || !seal.Predicate.Equal(cxinteraction.StrictReference(cxcontract.Mode)) {
		t.Fatalf("recovery mutated the original seal: %+v", seal)
	}
}

func TestRecoveryNeverCommitsTheIncompleteOriginalTrace(t *testing.T) {
	// The Linux Codex 0.163.0 failure: input closed at thread/started, so
	// the turn never started and the supervisor sealed a protocol fault.
	incomplete := nativeSetupTrace()[:7]
	stdout := []byte(strings.Join(incomplete, "\n") + "\n")
	recoverer, ok := cxinteraction.NewInterpreter(cxcontract.Mode).(predicate.RecoveryInterpreter)
	if !ok {
		t.Fatal("current interpreter is not a recoverer")
	}
	for name, alter := range map[string]func(*exitrecord.ProviderExitRecord){
		"sealed protocol fault": func(s *exitrecord.ProviderExitRecord) { s.Error = "interactive protocol fault" },
		"clean seal":            func(*exitrecord.ProviderExitRecord) {},
	} {
		seal := cxfixture.AlteredSeal(stdout, nil, func(s *exitrecord.ProviderExitRecord) {
			s.Predicate = cxinteraction.StrictReference(cxcontract.Mode)
			alter(s)
		})
		var answer bytes.Buffer
		result, err := recoverer.Recover(predicate.Input{Seal: seal}, &cxfixture.Evidence{Stdout: stdout}, &answer)
		if err != nil || result.Verdict != task.VerdictRejected || answer.Len() != 0 {
			t.Fatalf("%s result=%+v answer=%q err=%v", name, result, answer.String(), err)
		}
	}
	complete := []byte(strings.Join(joinTrace(nativeSetupTrace(), standardTurnTrace()), "\n") + "\n")
	faulted := cxfixture.AlteredSeal(complete, nil, func(s *exitrecord.ProviderExitRecord) {
		s.Predicate = cxinteraction.StrictReference(cxcontract.Mode)
		s.Error = "interactive protocol fault"
	})
	result, err := recoverer.Recover(predicate.Input{Seal: faulted}, &cxfixture.Evidence{Stdout: complete}, &bytes.Buffer{})
	if err != nil || result.Verdict != task.VerdictRejected {
		t.Fatalf("a nonempty sealed error recovered: %+v err=%v", result, err)
	}
}

func TestRecoveryRefusesSourcesOutsideItsDeclaration(t *testing.T) {
	current, strict := cxinteraction.NewInterpreter(cxcontract.Mode), cxinteraction.NewStrictInterpreter(cxcontract.Mode)
	for _, test := range []struct {
		name        string
		interpreter predicate.Interpreter
		source      predicateref.PredicateRef
		want        bool
	}{
		{"current from v2", current, cxinteraction.StrictReference(cxcontract.Mode), true},
		{"current from v1", current, cxinteraction.HistoricalReference(cxcontract.Mode), false},
		{"current from itself", current, cxinteraction.CurrentReference(cxcontract.Mode), false},
		{"current from other mode", current, cxinteraction.StrictReference(cxcontract.WorkspaceWriteMode), false},
		{"v2 from v1", strict, cxinteraction.HistoricalReference(cxcontract.Mode), true},
		{"v2 from itself", strict, cxinteraction.StrictReference(cxcontract.Mode), false},
		{"v2 from current", strict, cxinteraction.CurrentReference(cxcontract.Mode), false},
		{"v1 from anything", cxinteraction.NewHistoricalInterpreter(cxcontract.Mode), cxinteraction.HistoricalReference(cxcontract.Mode), false},
	} {
		recoverer, ok := test.interpreter.(predicate.RecoveryInterpreter)
		if !ok || recoverer.CanRecover(test.source) != test.want {
			t.Fatalf("%s: CanRecover=%v want=%v", test.name, ok && recoverer.CanRecover(test.source), test.want)
		}
	}
	recoverer, ok := current.(predicate.RecoveryInterpreter)
	if !ok {
		t.Fatal("current interpreter is not a recoverer")
	}
	seal := cxfixture.Seal(nil, nil)
	seal.Predicate = cxinteraction.HistoricalReference(cxcontract.Mode)
	if _, err := recoverer.Recover(predicate.Input{Seal: seal}, &cxfixture.Evidence{}, &bytes.Buffer{}); !errors.Is(err, task.ErrIncompatiblePredicate) {
		t.Fatalf("recovery from v1 by the current interpreter: %v", err)
	}
}
