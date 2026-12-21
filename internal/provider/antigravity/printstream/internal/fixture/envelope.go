package fixture

import "encoding/json"

type envelope struct {
	ConversationID string         `json:"conversation_id"`
	Status         string         `json:"status"`
	Response       string         `json:"response,omitempty"`
	Error          *string        `json:"error,omitempty"`
	Usage          map[string]int `json:"usage,omitempty"`
}

func (e envelope) encode() []byte {
	encoded, err := json.Marshal(e)
	if err != nil {
		panic(err)
	}
	return encoded
}

func WithResponse(id, status string, responseJSON []byte, extras string) []byte {
	header := envelope{ConversationID: id, Status: status}.encode()
	// Parser tests supply raw wire fragments, including incomplete JSON.
	out := append(header[:len(header)-1], `,"response":`...)
	out = append(out, responseJSON...)
	out = append(out, extras...)
	return append(out, '}')
}

func WithError(id, status, diagnostic string) []byte {
	return envelope{
		ConversationID: id,
		Status:         status,
		Response:       "answer",
		Error:          &diagnostic,
		Usage:          map[string]int{"total_tokens": 2},
	}.encode()
}

func Quote(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}
