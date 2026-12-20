package policy

import (
	"testing"

	agyenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/environment"
	agyinventory "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/inventory"
	printcontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/contract"
	agyruntime "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/runtime"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

func fixtureRuntime() agyruntime.Identity {
	return agyruntime.Identity{Executable: "/fixture/agy", Version: printcontract.Version, SHA256: taskdigest.ComputeSHA256([]byte("fixture runtime"))}
}

func fixtureProfileEnvironment(t *testing.T, home string) agyenv.Profile {
	t.Helper()
	environment, err := agyenv.Prepare([]string{"HOME=" + home}, false)
	if err != nil {
		t.Fatal(err)
	}
	return environment
}

func resolveFixturePolicy(t *testing.T, home, workspace string) effectivepolicy.EffectiveConfig {
	t.Helper()
	inventory, err := agyinventory.InventorySources(agyinventory.InventoryRequest{Home: home, Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	effective, err := Resolve(fixtureRuntime(), fixtureProfileEnvironment(t, home), inventory)
	if err != nil {
		t.Fatal(err)
	}
	return effective
}
