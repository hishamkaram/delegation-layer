package claude

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clevidence "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/evidencefixture"
	clregistryfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/registryfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestRegistryResolvesRetainedAndCurrentRevisionsByExactDigest(t *testing.T) {
	registry := clregistryfixture.New(t, Registration().Interpreters)
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		for _, reference := range []predicateref.PredicateRef{
			clcontract.UnscopedReference(mode), clcontract.ScopedReference(mode), clcontract.ReferenceForMode(mode),
			clcontract.UnscopedInteractionReference(mode), clcontract.ScopedInteractionReference(mode), clcontract.InteractionReference(mode),
		} {
			resolved, err := registry.Resolve(reference)
			if err != nil || !resolved.Reference().Equal(reference) {
				t.Fatalf("%s/%s resolved %v err=%v", reference.Mode, reference.Version, resolved, err)
			}
		}
		unknown := clcontract.ScopedReference(mode)
		unknown.SHA256 = strings.Repeat("0", 64)
		if _, err := registry.Resolve(unknown); !errors.Is(err, task.ErrIncompatiblePredicate) {
			t.Fatalf("%s unknown digest under a retained version resolved: %v", mode, err)
		}
	}
}

func TestRetainedRevisionsAreReplayOnlyAndNeverRecoverySources(t *testing.T) {
	registry := clregistryfixture.New(t, Registration().Interpreters)
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		if _, err := registry.ResolveRecovery(clcontract.UnscopedReference(mode)); !errors.Is(err, predicate.ErrRecoveryUnsupported) {
			t.Fatalf("%s retained print alias gained a recovery role: %v", mode, err)
		}
		recovery, err := registry.ResolveRecovery(clcontract.UnscopedInteractionReference(mode))
		if err != nil || !recovery.Target().Equal(clcontract.AuthenticationInteractionReference(mode)) {
			t.Fatalf("%s interactive-v4 recovery=%v err=%v", mode, recovery, err)
		}
	}
	retained := []predicateref.PredicateRef{clcontract.UnscopedReference(clcontract.Mode), clcontract.UnscopedReference(clcontract.WorkspaceWriteMode), clcontract.UnscopedInteractionReference(clcontract.Mode), clcontract.UnscopedInteractionReference(clcontract.WorkspaceWriteMode)}
	for _, interpreter := range Registration().Interpreters {
		if recovery, ok := interpreter.(predicate.RecoveryInterpreter); ok {
			requireRetainedRecoveryRoles(t, recovery, retained)
		}
	}
}

// requireRetainedRecoveryRoles requires only the frozen interactive-v8
// to accept a retained source, and no retained revision to recover anything.
func requireRetainedRecoveryRoles(t *testing.T, recovery predicate.RecoveryInterpreter, retained []predicateref.PredicateRef) {
	t.Helper()
	reference := recovery.Reference()
	for _, source := range retained {
		if recovery.CanRecover(source) != (reference.Equal(clcontract.AuthenticationInteractionReference(source.Mode)) && source.Version == "interactive-v4") {
			t.Fatalf("%s/%s recovery eligibility of %s/%s", reference.Mode, reference.Version, source.Mode, source.Version)
		}
	}
	if !clcontract.IsUnscopedReference(reference.Mode, reference) && reference.Version != "interactive-v4" {
		return
	}
	if _, err := recovery.Recover(predicate.Input{Seal: clevidence.Seal(nil, reference)}, &clevidence.Evidence{}, new(strings.Builder)); !errors.Is(err, task.ErrIncompatiblePredicate) {
		t.Fatalf("%s retained revision became a recovery target: %v", reference.Version, err)
	}
}

// followUpTraceForMode is the native follow-up trace with the init line of mode.
