package nativecatalog

import (
	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

// Predicates contains only compiled interpretation contracts. Resolving
// one never launches a provider or claims current runtime readiness.
// Retain the original fixture contract so adding an adapter cannot invalidate
// collection of previously sealed evidence.
func Predicates() predicate.Registry {
	return New().Registry()
}
