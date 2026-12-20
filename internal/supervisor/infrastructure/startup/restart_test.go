package startup_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/authfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestRuntimeRestartLegacyPublicationDigestAndCapability(t *testing.T) {
	f := authfixture.New(t)
	legacy := f.Publication
	legacy.RuntimeRestartProtocol = 0
	data, err := controlrecord.MarshalCanonical(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("runtime_restart_protocol")) {
		t.Fatal("legacy publication gained a capability field")
	}
	digest, err := legacy.Digest(f.Intent, f.Assumption)
	if err != nil || digest != taskdigest.ComputeSHA256(data) {
		t.Fatalf("legacy publication digest changed: %v", err)
	}
	current := legacy
	current.RuntimeRestartProtocol = infraprotocol.RuntimeRestartProtocolVersion
	if err = current.Validate(f.Intent, f.Assumption); err != nil {
		t.Fatal(err)
	}
	current.RuntimeRestartProtocol++
	if err = current.Validate(f.Intent, f.Assumption); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("unsupported restart protocol accepted: %v", err)
	}
}
