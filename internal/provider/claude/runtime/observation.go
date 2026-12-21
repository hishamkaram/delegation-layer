package runtime

import (
	"encoding/json"
	"fmt"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// RuntimeOnly accepts a runtime-only probe for this executable and definition.
func RuntimeOnly(cli providercli.CLIInfo, definitionDigest string, data json.RawMessage) (providerfacts.RuntimeFacts, error) {
	facts, decodeErr := providerfacts.DecodeInspectionFacts(data)
	if decodeErr != nil || taskdigest.ValidateSHA256(definitionDigest) != nil || facts.Runtime == nil || facts.Native != nil || facts.Runtime.Executable != cli.Path || facts.Runtime.SHA256 != cli.SHA256 {
		return providerfacts.RuntimeFacts{}, fmt.Errorf("%w: invalid runtime inspection facts", clcontract.ErrUnsupportedProfile)
	}
	return *facts.Runtime, nil
}
