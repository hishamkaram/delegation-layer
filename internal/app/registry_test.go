package app

import (
	"errors"
	"testing"

	codexcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream"
	claudecontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestProductionCollectionRegistryRetainsExactContracts(t *testing.T) {
	registry := (Dependencies{ResourceChecker: resourcecheck.Clear()}).storeDependencies().registry()
	for _, reference := range []predicateref.PredicateRef{
		predicateref.FixturePredicateRef(),
		printstream.NewPrintInterpreter().Reference(), printstream.NewCurrentPrintInterpreter().Reference(),
		codexcontract.LegacyReference(), claudecontract.LegacyReference(),
	} {
		interpreter, err := registry.Resolve(reference)
		if err != nil {
			t.Fatalf("resolve %s: %v", reference.Adapter, err)
		}
		if !interpreter.Reference().Equal(reference) {
			t.Fatalf("resolved a different contract for %s", reference.Adapter)
		}
		changed := reference
		changed.SHA256 = taskdigest.ComputeSHA256([]byte("unregistered contract"))
		if _, err = registry.Resolve(changed); !errors.Is(err, task.ErrIncompatiblePredicate) {
			t.Fatalf("changed digest was accepted for %s: %v", reference.Adapter, err)
		}
	}
}
