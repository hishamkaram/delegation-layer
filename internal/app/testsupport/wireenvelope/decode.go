package wireenvelope

import (
	"encoding/json"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

func Decode(t *testing.T, response remoteprotocol.Response) controlresponse.Envelope {
	t.Helper()
	if response.Failure != nil {
		t.Fatalf("remote operation failed: %+v", response.Failure)
	}
	var envelope controlresponse.Envelope
	if err := json.Unmarshal(response.Envelope, &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope
}
