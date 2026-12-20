package output

import (
	"bytes"
	"encoding/json"
	"testing"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
)

func TestAccessMigrationAcceptanceNamesProfileMigrationCommand(t *testing.T) {
	var output, diagnostic bytes.Buffer
	code := Present(gatewayreply.Response{SchemaVersion: 1, Command: "gateway", Action: "access"}, deviceclient.ErrMigrationAcceptanceRequired, true, &output, &diagnostic)
	var response gatewayreply.Response
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if code != 1 || response.Failure != "migration_acceptance_required" || response.NextAction != "run_gateway_access_migrate_with_acceptance" {
		t.Fatalf("wrong profile migration guidance: %+v exit=%d", response, code)
	}
}
