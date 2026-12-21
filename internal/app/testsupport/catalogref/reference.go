package catalogref

import (
	"testing"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// Require returns the registered interpreter reference with the exact
// mode, version, and digest; a version label alone is never a selector.
func Require(t *testing.T, registration commonprovider.Registration, mode, version, digest string) predicateref.PredicateRef {
	t.Helper()
	for _, interpreter := range registration.Interpreters {
		if reference := interpreter.Reference(); reference.Mode == mode && reference.Version == version && reference.SHA256 == digest {
			return reference
		}
	}
	t.Fatalf("%s %s %s %s is not registered", registration.Description.ID, mode, version, digest)
	return predicateref.PredicateRef{}
}
