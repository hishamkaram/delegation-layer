package control

import (
	"errors"
	"path/filepath"
	"testing"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/taskfixture"
)

func TestInfrastructureTargetPinRefusesOtherActualStore(t *testing.T) {
	first, second := taskfixture.NewHelperAdmissionFixture(t), taskfixture.NewHelperAdmissionFixture(t)
	pin, err := first.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = CheckInfrastructureTarget(t.Context(), first.Store, pin); err != nil {
		t.Fatal(err)
	}
	if err = CheckInfrastructureTarget(t.Context(), second.Store, pin); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("other root accepted as captured target: %v", err)
	}
	if pin.Root() != filepath.Clean(first.Store.Root) {
		t.Fatal("target pin changed")
	}
}
