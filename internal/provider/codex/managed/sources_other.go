//go:build !darwin

package managed

import (
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

func Sources() ([]effectivepolicy.PolicySourceDigest, error) {
	// Darwin exposes an additional managed-preference API. Portable policy
	// files are still inventoried by policy.go; unavailable native metadata is
	// optional and must not make the provider unsupported.
	return nil, nil
}
