package route

import (
	"encoding/json"
	"fmt"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerhelp "github.com/hishamkaram/delegation-layer/internal/provider/help"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func helpProjector(request taskspec.TaskRecord) func([]byte) (json.RawMessage, error) {
	flags := []string{"--input-format", "--output-format", "--verbose", "--permission-prompts", "--permission-mode", "--session-id", "--resume"}
	if effort := request.RequestedConfig.Effort; effort != "" && effort != "default" {
		flags = append(flags, "--effort")
	}
	return func(help []byte) (json.RawMessage, error) {
		for _, flag := range flags {
			if !providerhelp.ContainsCLIFlag(help, flag) {
				return nil, fmt.Errorf("%w: missing forwarded flag %s", providercontract.ErrProfileUnavailable, flag)
			}
		}
		return json.RawMessage(`{"forwarded_flags_verified":true}`), nil
	}
}
