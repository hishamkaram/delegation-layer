package commandfixture

import (
	"testing"

	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/servicefixture"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

func Dependencies(t *testing.T, client sdk.Client) gatewayoptions.Dependencies {
	t.Helper()
	executable, err := verifiedexec.LocatePath("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	return gatewayoptions.Dependencies{Client: client, Executable: executable, Predicates: predicate.Default(), Environment: []string{}, Services: servicefixture.Factory{Service: &servicefixture.Manager{}}}
}
