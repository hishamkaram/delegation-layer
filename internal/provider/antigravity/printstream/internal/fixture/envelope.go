package fixture

import (
	"encoding/json"
)

func WithResponse(id, status string, responseJSON []byte, extras string) []byte {
	return []byte(`{"conversation_id":` + Quote(id) + `,"status":` + Quote(status) + `,"response":` + string(responseJSON) + extras + `}`)
}

func WithError(id, status, diagnostic string) []byte {
	return []byte(`{"conversation_id":` + Quote(id) + `,"status":` + Quote(status) + `,"response":"answer","error":` + Quote(diagnostic) + `,"usage":{"total_tokens":2}}`)
}

func Quote(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}
