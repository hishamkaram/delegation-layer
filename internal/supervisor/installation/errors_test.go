package installation

import (
	"errors"
	"os"
	"os/exec"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func TestRecoveryCandidatePreservesJoinedBundleFaults(t *testing.T) {
	original := errors.Join(queueprotocol.ErrConfiguration, os.ErrNotExist, os.ErrPermission)
	classified := classifyUnavailableBundledPair(original)
	var unavailable *unavailableBundledPairError
	if errors.As(classified, &unavailable) || !errors.Is(classified, os.ErrPermission) || !errors.Is(classified, os.ErrNotExist) {
		t.Fatalf("joined bundle fault became unavailable: %v", classified)
	}
	missing := classifyUnavailableBundledPair(errors.Join(queueprotocol.ErrConfiguration, os.ErrNotExist))
	if !errors.As(missing, &unavailable) || !errors.Is(missing, os.ErrNotExist) || !errors.Is(missing, queueprotocol.ErrConfiguration) {
		t.Fatalf("genuine bundle absence lost diagnostic causes: %v", missing)
	}
}

func TestRecoveryCandidateKeepsPATHAbsenceAndIndependentFaults(t *testing.T) {
	missing := classifyUnavailableBundledPair(errors.Join(queueprotocol.ErrConfiguration, os.ErrNotExist))
	joined := errors.Join(missing, exec.ErrNotFound)
	if !UnavailableBundledPair(joined) || !errors.Is(joined, exec.ErrNotFound) {
		t.Fatalf("PATH absence lost optional bundle classification or diagnostic: %v", joined)
	}
	fault := errors.Join(joined, os.ErrPermission)
	if UnavailableBundledPair(fault) || !errors.Is(fault, os.ErrPermission) {
		t.Fatalf("independent PATH fault became optional absence: %v", fault)
	}
}
