package remotecommands

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
)

func TestControlParsingFailureSettlesAtSubmission(t *testing.T) {
	failure := errors.New("invalid local control file")
	_, err := (Client{}).runRemoteTaskOperation(t.Context(), originRequest{Command: "reply", controlError: failure}, remote.Coordinator{}, nil)
	if !errors.Is(err, failure) {
		t.Fatalf("control parsing error lost: %v", err)
	}
}
