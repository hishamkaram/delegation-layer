package opencode

import (
	"slices"
	"testing"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp"
	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runcontract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestDescriptionAdvertisesDirectRuntimeCapabilities(t *testing.T) {
	description := Description()
	if description.ID != oclaunch.Provider || !description.Discoverable {
		t.Fatalf("description=%+v", description)
	}
	if !slices.Equal(description.SupportedModes, []string{oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite}) {
		t.Fatalf("modes=%q", description.SupportedModes)
	}
	if len(description.Runtime.RequiredFlags) != 0 || !slices.Equal(description.Runtime.HelpArgs, []string{"acp"}) {
		t.Fatalf("runtime=%+v", description.Runtime)
	}
	if interaction := description.Interaction; !slices.Contains(description.SupportedOptions, providercontract.OptionInteractive) ||
		!interaction.Clarification || !interaction.Steering || !slices.Equal(interaction.SupportedModes, description.SupportedModes) {
		t.Fatalf("interactive capability=%+v options=%q", interaction, description.SupportedOptions)
	}
	assertOpenCodeRegistration(t, Registration())
}

// assertOpenCodeRegistration requires every ACP and run reference, for both
// modes, to be registered exactly once and in that order.
func assertOpenCodeRegistration(t *testing.T, registration commonprovider.Registration) {
	t.Helper()
	var want []predicateref.PredicateRef
	for _, references := range []func(string) predicateref.PredicateRef{
		acpprotocol.ReferenceForMode, acpprotocol.InteractiveReferenceForMode, acpprotocol.V1ReferenceForMode, runcontract.ReferenceForMode, runcontract.HistoricalCurrentV4ReferenceForMode, runcontract.HistoricalCurrentReferenceForMode, runcontract.HistoricalReferenceForMode, runcontract.LegacyReferenceForMode,
	} {
		want = append(want, references(oclaunch.ModeReadOnly), references(oclaunch.ModeWorkspaceWrite))
	}
	if registration.Prepare == nil || registration.PrepareExisting == nil || registration.PrepareSuccessor == nil || len(registration.Interpreters) != len(want) {
		t.Fatalf("registration has %d interpreters, want %d", len(registration.Interpreters), len(want))
	}
	seen := map[predicateref.PredicateRef]bool{}
	for index, interpreter := range registration.Interpreters {
		reference := interpreter.Reference()
		if !reference.Equal(want[index]) || seen[reference] {
			t.Fatalf("interpreter %d reference=%+v want %+v exactly once", index, reference, want[index])
		}
		seen[reference] = true
	}
	if !registration.Interpreters[0].Reference().Equal(acpprotocol.ReferenceForMode(oclaunch.ModeReadOnly)) || acpprotocol.ReferenceForMode(oclaunch.ModeWorkspaceWrite).Version != acpprotocol.PredicateVersion {
		t.Fatal("the current references are not the ACP predicate")
	}
}
