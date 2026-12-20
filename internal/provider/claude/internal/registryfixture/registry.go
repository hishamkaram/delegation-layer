package registryfixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

func New(t *testing.T, interpreters []predicate.Interpreter) predicate.Registry {
	t.Helper()
	registry, err := predicate.New(interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}
