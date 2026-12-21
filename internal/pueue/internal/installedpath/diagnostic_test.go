package installedpath

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"golang.org/x/sys/unix"
)

func TestExecutableFactJoinedAbsenceAndIOFaultIsUnusable(t *testing.T) {
	for _, absence := range []error{os.ErrNotExist, fmt.Errorf("%w: executable unavailable: %w", protocol.ErrConfiguration, os.ErrNotExist)} {
		cause := errors.Join(absence, unix.EIO)
		err := Fact("recorded_client", "/fixture/missing/pueue", cause)
		var fact *controlfact.ControlFactError
		if !errors.As(err, &fact) || fact.ReasonCode != "installation_unusable" || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, unix.EIO) {
			t.Fatalf("independent executable fault was classified as simple absence: %v", err)
		}
	}
}
