package savedbinding_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/savedbinding"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/savedfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"

	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestInfrastructureSavedBindingCanonicalSlots(t *testing.T) {
	for _, kind := range []infrabinding.SavedBindingKind{
		infrabinding.SavedBindingTaskMetadata, infrabinding.SavedBindingTaskSubmission,
		infrabinding.SavedBindingTaskStop, infrabinding.SavedBindingWorkspaceRequest,
	} {
		t.Run(string(kind), func(t *testing.T) {
			for _, state := range []string{"matching", "missing slot", "corrupt slot", "different binding", "different root", "external config", "cancelled"} {
				t.Run(state, func(t *testing.T) {
					checkInfrastructureSavedBindingCase(t, kind, state)
				})
			}
		})
	}
}

func checkInfrastructureSavedBindingCase(t *testing.T, kind infrabinding.SavedBindingKind, state string) {
	t.Helper()
	fixture := savedfixture.New(t, kind, state != "external config")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fixture = changeInfrastructureSavedBindingCase(t, fixture, state)
	if state == "cancelled" {
		cancel()
	}
	before := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)
	binding, err := savedbinding.Resolve(ctx, fixture.Store, fixture.Source)
	if state == "matching" {
		if err != nil || binding != fixture.Binding {
			t.Fatalf("canonical slot binding = %#v, %v", binding, err)
		}
	} else if err == nil || binding != (supervisorref.SupervisorRef{}) {
		t.Fatalf("invalid source accepted: binding %#v, error %v", binding, err)
	}
	if state == "cancelled" && !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	if after := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("saved source resolution changed rooted state")
	}
}

func changeInfrastructureSavedBindingCase(t *testing.T, fixture savedfixture.State, state string) savedfixture.State {
	t.Helper()
	switch state {
	case "missing slot":
		if err := os.Remove(fixture.Slot); err != nil {
			t.Fatal(err)
		}
	case "corrupt slot":
		testfile.Write(t, fixture.Slot, []byte("{"))
	case "different binding":
		changed := fixture.Binding
		changed.Endpoint = "unix:/other/socket"
		digest, err := infrabinding.SavedBindingDigest(changed)
		if err != nil {
			t.Fatal(err)
		}
		fixture.Source.BindingSHA256 = digest
	case "different root":
		fixture.Source.RootID = strings.Repeat("f", 32)
	}
	return fixture
}
