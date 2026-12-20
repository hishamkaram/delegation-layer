package schedulecli

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"
)

func Create(t *testing.T, a commandinput.Values) (controlresponse.Envelope, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := app.Run(schedulefixture.CreateArgv(a), &stdout, &stderr, app.Dependencies{})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("decode create response: %v; stderr=%s", err, stderr.String())
	}
	return response, code
}
