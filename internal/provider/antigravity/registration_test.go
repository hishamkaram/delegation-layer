package antigravity

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestDescriptionExposesRuntimeCapabilities(t *testing.T) {
	description := Description()
	if description.ID != agycontract.Provider || !description.Discoverable || len(description.SupportedModes) != 2 || description.SupportedModes[0] != agycontract.ModeReadOnly || description.SupportedModes[1] != agycontract.ModeWorkspaceWrite {
		t.Fatalf("unexpected description: %+v", description)
	}
	if len(description.Runtime.RequiredFlags) == 0 {
		t.Fatalf("runtime flag requirements are missing: %+v", description)
	}
	registration := Registration()
	if registration.Prepare == nil {
		t.Fatalf("registration did not expose preparation and interpreters: %+v", registration)
	}
	registry, err := predicate.New(registration.Interpreters...)
	if err != nil {
		t.Fatalf("invalid or duplicate registered reference: %v", err)
	}
	if _, err := registry.Resolve(printstream.NewPrintInterpreter().Reference()); err != nil {
		t.Fatalf("legacy envelope predicate is not resolvable: %v", err)
	}
	for _, mode := range []string{agycontract.ModeReadOnly, agycontract.ModeWorkspaceWrite} {
		for _, ref := range []predicateref.PredicateRef{
			printstream.NewHistoricalCurrentPrintInterpreterForMode(mode).Reference(),
			printstream.NewCurrentPrintInterpreterForMode(mode).Reference(),
			printstream.NewHistoricalRecordPrintInterpreter(mode).Reference(),
			printstream.NewRecordPrintInterpreter(mode).Reference(),
			acpprotocol.NewInterpreter(mode).Reference(),
		} {
			if _, err := registry.Resolve(ref); err != nil {
				t.Fatalf("required predicate %+v is not resolvable: %v", ref, err)
			}
		}
	}
}

// New tasks stay ordinary unless the requester asks for an interactive one.
func TestDescriptionOffersInteractiveTasks(t *testing.T) {
	description := Description()
	if !description.Interaction.Clarification || !description.Interaction.Steering || len(description.Interaction.SupportedModes) != 2 || description.DefaultInteractive {
		t.Fatalf("unexpected interaction capabilities: %+v", description)
	}
}
