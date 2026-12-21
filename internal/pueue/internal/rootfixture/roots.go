package rootfixture

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func Roots(t *testing.T) (string, string) {
	t.Helper()
	base := testsupport.CanonicalTemp(t)
	stateRoot := filepath.Join(base, "state")
	WriteState(t, stateRoot)
	return base, stateRoot
}
