package finiteenv

import (
	"slices"
	"testing"

	originfixture "github.com/hishamkaram/delegation-layer/internal/app/launchorigin/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/execution/commandenv"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Selection(t *testing.T, a, b *taskdir.Store, requested string) (captured, selected, expected []string) {
	t.Helper()
	selection := providerSelectionBase(requested)
	old, err := infraorigin.NewOrigin(a.Root, a.RootID)
	if err != nil {
		t.Fatal(err)
	}
	captured = []string{"SELECTED=inherited", "DELEGATION_LAYER_PROCESS_SCOPE=finite-owner"}
	captured, err = infraorigin.WithOrigin(captured, old)
	if err != nil {
		t.Fatal(err)
	}
	selected = []string{"SELECTED=explicit", "CUSTOM=value", "RAW=\xff", "DELEGATION_LAYER_PROCESS_SCOPE=finite-owner"}
	if selection == "empty" {
		return captured, []string{}, []string{}
	}
	if selection == "inherited" {
		selected = nil
		expected = originfixture.WithoutOrigin(commandenv.Inherited(captured, b.Root))
		return captured, selected, expected
	}
	expected = slices.Clone(selected)
	selected, err = infraorigin.WithOrigin(selected, old)
	if err != nil {
		t.Fatal(err)
	}
	return captured, selected, expected
}

func providerSelectionBase(selection string) string {
	if selection == "refreshed" {
		return "explicit"
	}
	return selection
}
