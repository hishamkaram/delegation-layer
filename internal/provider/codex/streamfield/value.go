package streamfield

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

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

// Bool decodes a JSON true or false.
func Bool(value providerjson.Value) (bool, error) {
	raw, err := value.Raw(32)
	if err != nil {
		return false, err
	}
	var decoded bool
	if err = json.Unmarshal(raw, &decoded); err != nil {
		return false, taskinteraction.ErrInteractionRequest
	}
	return decoded, nil
}

// IsNull reports whether the value is JSON null without reading all of it.
func IsNull(value providerjson.Value) (bool, error) {
	position := value.Start
	for position < value.End {
		var one [1]byte
		n, err := value.Reader.ReadAt(one[:], position)
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		if n == 0 {
			return false, io.ErrUnexpectedEOF
		}
		if !strings.ContainsRune(" \t\r\n", rune(one[0])) {
			return one[0] == 'n', nil
		}
		position++
	}
	return false, io.ErrUnexpectedEOF
}
