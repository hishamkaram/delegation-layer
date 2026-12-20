package arguments

import (
	"slices"
	"strings"
	"testing"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	piruntime "github.com/hishamkaram/delegation-layer/internal/provider/pi/runtime"
)

func TestWorkspaceWriteContractBindsExactToolSet(t *testing.T) {
	contract := picontract.Contract(picontract.ModeWorkspaceWrite)
	if !strings.Contains(contract, `"tools":"`+picontract.WorkspaceWriteTools+`"`) {
		t.Fatalf("workspace-write contract does not document built-in tools %q: %s", picontract.WorkspaceWriteTools, contract)
	}
	request := pifixture.Request(picontract.ModeWorkspaceWrite)
	arguments, err := jsonArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(arguments, []string{"--mode", "json", "--tools", picontract.WorkspaceWriteTools}) {
		t.Fatalf("workspace-write plan=%q", arguments)
	}
	requirements := piruntime.RuntimeRequirements(picontract.ModeWorkspaceWrite)
	if !slices.Contains(requirements.RequiredFlags, "--tools") {
		t.Fatalf("workspace-write runtime capability omits --tools: %+v", requirements)
	}
}
