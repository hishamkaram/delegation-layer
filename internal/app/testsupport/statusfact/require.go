package statusfact

import (
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func Require(t *testing.T, response controlresponse.Envelope, expected controlresponse.ControlFact) {
	t.Helper()
	if response.ControlFact == nil || *response.ControlFact != expected {
		t.Fatalf("status lost its named control fact: got=%+v want=%+v", response.ControlFact, expected)
	}
}
