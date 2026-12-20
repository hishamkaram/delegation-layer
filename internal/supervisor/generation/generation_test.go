package generation

import (
	"context"
	"errors"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestGenerationResolutionKeepsPrivateAuthority(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	legacy := fixturegeneration.GenerationBinding(store.Root, "legacy")
	active := fixturegeneration.GenerationBinding(store.Root, "active")
	generationfixture.WriteGenerationGroup(t, store, InspectionGroup(store.RootID, legacy))
	var calls []supervisorref.SupervisorRef
	resolve := func(_ context.Context, _ string, saved supervisorref.SupervisorRef) (supervisorref.SupervisorRef, bool, error) {
		calls = append(calls, saved)
		return active, true, nil
	}
	got, err := resolvePrivateSupervisorGenerationUsing(t.Context(), store, legacy, resolve, inspectiongroup.ReadGroupHead)
	if err != nil {
		t.Fatal(err)
	}
	if !got.PrivateAuthority || !got.Found || got.Active != active || !got.GroupCleanupDue || got.GroupHead.Supervisor != legacy {
		t.Fatalf("private authority or pending group edge changed: %+v", got)
	}
	if len(calls) != 2 || calls[0] != legacy || calls[1] != legacy {
		t.Fatalf("private authority and exact group predecessor were not both resolved: %+v", calls)
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	if err != nil || migrated || head.Supervisor != legacy {
		t.Fatalf("observational resolution changed the group journal: head=%+v migrated=%t err=%v", head, migrated, err)
	}
}

func TestGenerationResolutionRejectsDisconnectedGroup(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	legacy := fixturegeneration.GenerationBinding(store.Root, "legacy")
	active := fixturegeneration.GenerationBinding(store.Root, "active")
	foreign := fixturegeneration.GenerationBinding(store.Root, "foreign")
	generationfixture.WriteGenerationGroup(t, store, InspectionGroup(store.RootID, legacy))
	resolve := func(_ context.Context, _ string, saved supervisorref.SupervisorRef) (supervisorref.SupervisorRef, bool, error) {
		if saved == active {
			return active, true, nil
		}
		return foreign, true, nil
	}
	_, err := resolvePrivateSupervisorGenerationUsing(t.Context(), store, active, resolve, inspectiongroup.ReadGroupHead)
	if !errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("disconnected group was accepted: %v", err)
	}
}

func TestGenerationResolutionPreservesHistoricalGroup(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	legacy := fixturegeneration.GenerationBinding(store.Root, "legacy")
	generationfixture.WriteGenerationGroup(t, store, InspectionGroup(store.RootID, legacy))
	got, err := resolvePrivateSupervisorGenerationUsing(t.Context(), store, legacy, privateSupervisorLifecycleUnavailable, inspectiongroup.ReadGroupHead)
	if err != nil || !got.Found || got.PrivateAuthority || got.Active != legacy || got.GroupCleanupDue {
		t.Fatalf("historical group fallback changed: resolution=%+v err=%v", got, err)
	}
}
