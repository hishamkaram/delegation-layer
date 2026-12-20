package readresponse

import (
	"bytes"
	"encoding/json"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

// Public app envelopes embed projections; their actual public decoder is the
// standard typed JSON decoder, not task control-record required-field reflection.
func Decode(data []byte, response *controlresponse.Envelope) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(response)
}
