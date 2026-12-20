//go:build !darwin

package observe

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func TestRuntimeSessionOmittedOffMacOS(t *testing.T) {
	result := controlresponse.New("supervisor")
	Attach(t.Context(), t.TempDir(), func() pueue.Options { return pueue.Options{} }, &result)
	if result.RuntimeSession != nil {
		t.Fatalf("runtime_session attached off macOS: %+v", result.RuntimeSession)
	}
}
