//go:build linux || darwin

package lifetime_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/nativeproof"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/proofreceipt"
)

func TestNativeBackendProof(t *testing.T) { proofreceipt.Run(t, nativeproof.Exercise) }
