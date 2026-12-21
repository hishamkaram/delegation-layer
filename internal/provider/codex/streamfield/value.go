package streamfield

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

const (
	MaxItemIDBytes   = 256
	MaxItemTypeBytes = 128
	ItemCompleted    = "item.completed"
	AgentMessage     = "agent_message"
)

func RequiredString(fields map[string]providerjson.Value, name string, limit int) (string, error) {
	value, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("missing %s", name)
	}
	decoded, err := value.String(limit)
	if err != nil {
		return "", fmt.Errorf("%s is not a bounded string", name)
	}
	return decoded, nil
}

func Params(fields map[string]providerjson.Value) (providerjson.Value, error) {
	params, ok := fields["params"]
	if !ok {
		return providerjson.Value{}, taskinteraction.ErrInteractionRequest
	}
	return params, nil
}
