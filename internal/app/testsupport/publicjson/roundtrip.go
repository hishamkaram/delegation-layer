package publicjson

import (
	"bytes"
	"encoding/json"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
)

func RoundTrip(t *testing.T, command string, response controlresponse.Envelope, cause error) controlresponse.Envelope {
	t.Helper()
	var stdout bytes.Buffer

	if err := responsejson.WriteResponse(&stdout, command, &response, cause); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}
