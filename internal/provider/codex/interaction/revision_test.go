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
	"interactive-v3": {
		cxcontract.Mode:               "3a206bd66103d5a52201e8f98c4636a028caa5799ee5b439699e03b28b1ab1e9",
		cxcontract.WorkspaceWriteMode: "4eb8991c56850f2f1dc7a8c3e7c00f6aa5e09493b487bd24ea9c05a445ffb8a8",
		cxcontract.UnrestrictedMode:   "5d1de2d37b0de058636102243e29e2e8f22c4fb006ca09f2d073b6b8f900879c",
	},
}

func TestShippedInteractivePredicatesAreFrozen(t *testing.T) {
	for version, referenceFor := range map[string]func(string) predicateref.PredicateRef{
		"interactive-v1": cxinteraction.HistoricalReference,
		"interactive-v2": cxinteraction.StrictReference,
		"interactive-v3": cxinteraction.TolerantReference,
	} {
		for mode, digest := range frozenInteractionDigests[version] {
			if reference := referenceFor(mode); reference.Version != version || reference.SHA256 != digest || !hasCodexInterpreter(reference) {
				t.Fatalf("%s %s reference changed or is not registered: %+v", version, mode, reference)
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
		if current.Version != "interactive-v4" || current.Adapter != cxcontract.Provider || current.Mode != mode {
			t.Fatalf("current reference=%+v", current)
		}
		if current.SHA256 != taskdigest.ComputeSHA256([]byte(cxinteraction.CurrentContract+mode+"\n")) {
			t.Fatalf("current digest does not cover canonical contract bytes: %+v", current)
		}
		for _, frozen := range []predicateref.PredicateRef{cxinteraction.HistoricalReference(mode), cxinteraction.StrictReference(mode), cxinteraction.TolerantReference(mode)} {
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
			cxinteraction.StrictReference(mode):     cxinteraction.TolerantReference(mode),
		} {
			recovery, recoverErr := registry.ResolveRecovery(source)
			if recoverErr != nil || !recovery.Target().Equal(target) {
				t.Fatalf("%s recovery of %+v = %v, %v", mode, source, recovery, recoverErr)
			}
		}
		for _, reference := range []predicateref.PredicateRef{cxinteraction.TolerantReference(mode), cxinteraction.CurrentReference(mode)} {
			if _, recoverErr := registry.ResolveRecovery(reference); !errors.Is(recoverErr, predicate.ErrRecoveryUnsupported) {
				t.Fatalf("%s can be assessed again by a later revision: %v", reference.Version, recoverErr)
			}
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
	recoverer, ok := cxinteraction.NewTolerantInterpreter(cxcontract.Mode).(predicate.RecoveryInterpreter)
	if !ok || !recoverer.CanRecover(seal.Predicate) || !recoverer.Target().Equal(cxinteraction.TolerantReference(cxcontract.Mode)) {
		t.Fatal("interactive-v3 interpreter does not declare interactive-v2 recovery")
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
	recoverer, ok := cxinteraction.NewTolerantInterpreter(cxcontract.Mode).(predicate.RecoveryInterpreter)
	if !ok {
		t.Fatal("interactive-v3 interpreter is not a recoverer")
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
	current, tolerant, strict := cxinteraction.NewInterpreter(cxcontract.Mode), cxinteraction.NewTolerantInterpreter(cxcontract.Mode), cxinteraction.NewStrictInterpreter(cxcontract.Mode)
	for _, test := range []struct {
		name        string
		interpreter predicate.Interpreter
		source      predicateref.PredicateRef
		want        bool
	}{
		{"current from v3", current, cxinteraction.TolerantReference(cxcontract.Mode), false},
		{"current from v2", current, cxinteraction.StrictReference(cxcontract.Mode), false},
		{"current from itself", current, cxinteraction.CurrentReference(cxcontract.Mode), false},
		{"v3 from v2", tolerant, cxinteraction.StrictReference(cxcontract.Mode), true},
		{"v3 from v1", tolerant, cxinteraction.HistoricalReference(cxcontract.Mode), false},
		{"v3 from itself", tolerant, cxinteraction.TolerantReference(cxcontract.Mode), false},
		{"v3 from other mode", tolerant, cxinteraction.StrictReference(cxcontract.WorkspaceWriteMode), false},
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
	recoverer, ok := tolerant.(predicate.RecoveryInterpreter)
	if !ok {
		t.Fatal("interactive-v3 interpreter is not a recoverer")
	}
	seal := cxfixture.Seal(nil, nil)
	seal.Predicate = cxinteraction.HistoricalReference(cxcontract.Mode)
	if _, err := recoverer.Recover(predicate.Input{Seal: seal}, &cxfixture.Evidence{}, &bytes.Buffer{}); !errors.Is(err, task.ErrIncompatiblePredicate) {
		t.Fatalf("recovery from v1 by the interactive-v3 interpreter: %v", err)
	}
}
