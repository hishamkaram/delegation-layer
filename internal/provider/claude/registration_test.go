package claude

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clregistryfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/registryfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestDescriptionExposesRuntimeCapabilities(t *testing.T) {
	description := Description()
	if description.ID != clcontract.Provider || !description.Discoverable || !slices.Contains(description.SupportedModes, clcontract.Mode) || !slices.Contains(description.SupportedModes, clcontract.WorkspaceWriteMode) {
		t.Fatalf("unexpected description: %+v", description)
	}
	if len(description.Runtime.RequiredFlags) == 0 {
		t.Fatalf("runtime flag requirements are missing: %+v", description)
	}
	registration := Registration()
	if registration.Prepare == nil {
		t.Fatalf("registration did not expose preparation and interpreter: %+v", registration)
	}
	registry := clregistryfixture.New(t, Registration().Interpreters)
	for _, ref := range []predicateref.PredicateRef{
		clcontract.ReferenceForMode(clcontract.Mode),
		clcontract.ReferenceForMode(clcontract.WorkspaceWriteMode),
		clcontract.HistoricalNativeReferenceForMode(clcontract.Mode),
		clcontract.HistoricalNativeReferenceForMode(clcontract.WorkspaceWriteMode),
		clcontract.LegacyNativeReferenceForMode(clcontract.Mode),
		clcontract.LegacyNativeReferenceForMode(clcontract.WorkspaceWriteMode),
		clcontract.LegacyPortableReferenceForMode(clcontract.Mode),
		clcontract.LegacyPortableReferenceForMode(clcontract.WorkspaceWriteMode),
		clcontract.LegacyReference(),
		clcontract.PreviousNativeProbeReferenceForMode(clcontract.Mode),
		clcontract.PreviousNativeProbeReferenceForMode(clcontract.WorkspaceWriteMode),
		clcontract.PreAttributionReferenceForMode(clcontract.Mode),
		clcontract.PreAttributionReferenceForMode(clcontract.WorkspaceWriteMode),
		clcontract.PreAttributionInteractionReference(clcontract.Mode),
		clcontract.PreAttributionInteractionReference(clcontract.WorkspaceWriteMode),
		clcontract.UnscopedReference(clcontract.WorkspaceWriteMode),
		clcontract.UnscopedInteractionReference(clcontract.Mode),
		clcontract.UnscopedInteractionReference(clcontract.WorkspaceWriteMode),
		clcontract.UnscopedReference(clcontract.Mode),
		clcontract.ScopedReference(clcontract.Mode),
		clcontract.ScopedReference(clcontract.WorkspaceWriteMode),
		clcontract.ScopedInteractionReference(clcontract.Mode),
		clcontract.ScopedInteractionReference(clcontract.WorkspaceWriteMode),
		clcontract.ProjectionReference(clcontract.Mode),
		clcontract.ProjectionReference(clcontract.WorkspaceWriteMode),
		clcontract.AdvisoryReference(clcontract.Mode),
		clcontract.AdvisoryReference(clcontract.WorkspaceWriteMode),
		clcontract.AdvisoryInteractionReference(clcontract.Mode),
		clcontract.AdvisoryInteractionReference(clcontract.WorkspaceWriteMode),
		clcontract.AuthenticationInteractionReference(clcontract.Mode),
		clcontract.AuthenticationInteractionReference(clcontract.WorkspaceWriteMode),
	} {
		if _, err := registry.Resolve(ref); err != nil {
			t.Fatalf("required predicate %+v is not resolvable: %v", ref, err)
		}
	}
}

func TestInteractionRegistration(t *testing.T) {
	description := Description()
	registry := clregistryfixture.New(t, Registration().Interpreters)
	for _, ref := range []predicateref.PredicateRef{
		clcontract.InteractionReference(clcontract.Mode), clcontract.InteractionReference(clcontract.WorkspaceWriteMode),
		clcontract.HistoricalInteractionReference(clcontract.Mode), clcontract.HistoricalInteractionReference(clcontract.WorkspaceWriteMode),
		clcontract.PreviousInteractionReference(clcontract.Mode), clcontract.PreviousInteractionReference(clcontract.WorkspaceWriteMode),
	} {
		if _, err := registry.Resolve(ref); err != nil {
			t.Fatalf("interactive predicate %+v is not resolvable: %v", ref, err)
		}
	}
	if !description.Interaction.Clarification || !description.Interaction.Steering {
		t.Fatalf("wrong interaction capabilities: %+v", description.Interaction)
	}
	if !description.DefaultInteractive {
		t.Fatal("new claude:print tasks do not start interactive by default")
	}
}

func TestRetainedClaudeRevisionsAreReplayOnlyWithOneRecoveryTarget(t *testing.T) {
	registration := Registration()
	registry, err := predicate.New(registration.Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		tests := []struct {
			name   string
			source predicateref.PredicateRef
			target predicateref.PredicateRef
		}{
			{name: "native", source: clcontract.HistoricalNativeReferenceForMode(mode), target: clcontract.ReferenceForMode(mode)},
			{name: "previous probe", source: clcontract.PreviousNativeProbeReferenceForMode(mode), target: clcontract.ReferenceForMode(mode)},
			{name: "pre-attribution", source: clcontract.PreAttributionReferenceForMode(mode), target: clcontract.ReferenceForMode(mode)},
			{name: "interactive", source: clcontract.HistoricalInteractionReference(mode), target: clcontract.AuthenticationInteractionReference(mode)},
			{name: "interactive previous probe", source: clcontract.PreviousInteractionReference(mode), target: clcontract.AuthenticationInteractionReference(mode)},
			{name: "interactive pre-attribution", source: clcontract.PreAttributionInteractionReference(mode), target: clcontract.AuthenticationInteractionReference(mode)},
			{name: "interactive unscoped", source: clcontract.UnscopedInteractionReference(mode), target: clcontract.AuthenticationInteractionReference(mode)},
		}
		for _, test := range tests {
			t.Run(mode+"/"+test.name, func(t *testing.T) {
				resolved, resolveErr := registry.ResolveRecovery(test.source)
				if resolveErr != nil {
					t.Fatalf("resolve recovery: %v", resolveErr)
				}
				if !resolved.Target().Equal(test.target) {
					t.Fatalf("recovery target=%+v want=%+v", resolved.Target(), test.target)
				}
			})
		}
	}
}
