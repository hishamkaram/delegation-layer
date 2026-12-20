package processwatch

import (
	"os"
	"testing"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
)

func TestProcessIdentityForHostAcceptsNativeObservation(t *testing.T) {
	ref, err := ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err = processidentity.ValidateProcessIdentityForHost(ref); err != nil {
		t.Fatal(err)
	}
}
