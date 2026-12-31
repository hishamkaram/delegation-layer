package codex

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxinteraction "github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestDescriptionExposesRuntimeCapabilities(t *testing.T) {
	description := Description()
	if description.ID != cxcontract.Provider || !description.Discoverable || !slices.Contains(description.SupportedModes, cxcontract.Mode) || !slices.Contains(description.SupportedModes, cxcontract.WorkspaceWriteMode) {
		t.Fatalf("unexpected description: %+v", description)
	}
	if len(description.Runtime.RequiredFlags) == 0 || len(description.Runtime.HelpArgs) != 1 || description.Runtime.HelpArgs[0] != "exec" {
		t.Fatalf("runtime capability metadata is missing: %+v", description)
	}
	registration := Registration()
	if registration.Prepare == nil || registration.PrepareExisting == nil {
		t.Fatalf("registration did not expose preparation and interpreter: %+v", registration)
	}
	registry, err := predicate.New(registration.Interpreters...)
	if err != nil {
		t.Fatalf("invalid or duplicate registered reference: %v", err)
	}
	for _, ref := range []predicateref.PredicateRef{
		cxcontract.ReferenceForMode(cxcontract.Mode), cxcontract.ReferenceForMode(cxcontract.WorkspaceWriteMode),
		cxcontract.HistoricalV4ReferenceForMode(cxcontract.Mode), cxcontract.HistoricalV4ReferenceForMode(cxcontract.WorkspaceWriteMode), cxcontract.HistoricalV4ReferenceForMode(cxcontract.UnrestrictedMode),
		cxcontract.HistoricalV3ReferenceForMode(cxcontract.Mode), cxcontract.HistoricalV3ReferenceForMode(cxcontract.WorkspaceWriteMode),
		cxcontract.HistoricalCurrentRuntimeReferenceForMode(cxcontract.Mode), cxcontract.HistoricalCurrentRuntimeReferenceForMode(cxcontract.WorkspaceWriteMode),
		cxcontract.HistoricalRuntimeReferenceForMode(cxcontract.Mode), cxcontract.HistoricalRuntimeReferenceForMode(cxcontract.WorkspaceWriteMode),
		cxcontract.LegacyReference(),
	} {
		if _, err := registry.Resolve(ref); err != nil {
			t.Fatalf("required predicate %+v is not resolvable: %v", ref, err)
		}
	}
}

func TestInteractionRegistration(t *testing.T) {
	registration := Registration()
	description := Description()
	registry, err := predicate.New(registration.Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []predicateref.PredicateRef{
		cxinteraction.CurrentReference(cxcontract.Mode), cxinteraction.CurrentReference(cxcontract.WorkspaceWriteMode),
		cxinteraction.StrictReference(cxcontract.Mode), cxinteraction.StrictReference(cxcontract.WorkspaceWriteMode),
		cxinteraction.HistoricalReference(cxcontract.Mode), cxinteraction.HistoricalReference(cxcontract.WorkspaceWriteMode),
	} {
		if _, err := registry.Resolve(ref); err != nil {
			t.Fatalf("interactive predicate %+v is not resolvable: %v", ref, err)
		}
	}
	if !description.Interaction.Clarification || description.Interaction.Steering != true {
		t.Fatalf("wrong interaction capabilities: %+v", description.Interaction)
	}
}

func TestReviewRegistrationIsReadOnlyAndNonResumable(t *testing.T) {
	registration := ReviewRegistration()
	if registration.Description.ID != cxcontract.ReviewProvider || registration.Prepare == nil || registration.PrepareExisting == nil {
		t.Fatalf("review registration=%+v", registration)
	}
	if !slices.Contains(registration.Description.SupportedModes, cxcontract.Mode) || registration.Description.Continuation != providercontract.ContinuationUnsupported {
		t.Fatalf("review capabilities=%+v", registration.Description)
	}
	if !slices.Contains(registration.Description.RequiredOptions, providercontract.OptionReviewTarget) {
		t.Fatalf("review target contract=%+v", registration.Description)
	}
	registry, err := predicate.New(registration.Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Resolve(cxcontract.ReviewReference()); err != nil {
		t.Fatalf("review predicate is not resolvable: %v", err)
	}
	for _, interpreter := range registration.Interpreters {
		ref := interpreter.Reference()
		if ref.Adapter != cxcontract.ReviewProvider || ref.Mode != cxcontract.Mode {
			t.Fatalf("review registration includes an incompatible predicate: %+v", ref)
		}
	}
}
