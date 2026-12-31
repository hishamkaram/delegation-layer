package pi

import (
	"testing"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievidence "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/evidencefixture"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestPiCurrentPolicyEvaluatesThroughCatalogRegistry(t *testing.T) {
	catalog, err := commonprovider.NewCatalog(Registration())
	if err != nil {
		t.Fatal(err)
	}
	registry := catalog.Registry()
	stdout := pievidence.WithLines(pievidence.Stream(pifixture.UUID, "catalog answer", true), `{"type":"agent_settled","aborted":true}`)
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		for reference, wantVerdict := range map[string]string{picontract.ReferenceForMode(mode).Version: task.VerdictRejected, picontract.PreOutcomeVersionForMode(mode): task.VerdictCommitted} {
			resolved, resolveErr := registry.Resolve(picontract.ReferenceForVersion(mode, reference))
			if resolveErr != nil {
				t.Fatal(resolveErr)
			}
			if got := pievidence.Evaluate(t, resolved, stdout).Interpretation.Verdict; got != wantVerdict {
				t.Fatalf("%s v%s verdict=%q want %q", mode, reference, got, wantVerdict)
			}
		}
	}
}
