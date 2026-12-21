package schedulingrecord

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestReplacePrivateSchedulingEvidenceReportsSchedulingContext(t *testing.T) {
	stateRoot := filepath.Join(testsupport.CanonicalTemp(t), "state")
	rootfixture.WriteState(t, stateRoot)
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	destination := Path(stateRoot)
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}

	err := Replace(stateRoot, []byte("evidence"))
	if err == nil {
		t.Fatal("scheduling evidence replacement unexpectedly succeeded over a directory")
	}
	if !errors.Is(err, protocol.ErrConfiguration) {
		t.Fatalf("scheduling evidence replacement error = %v, want ErrConfiguration", err)
	}
	if !strings.Contains(err.Error(), "private scheduling evidence") {
		t.Fatalf("scheduling evidence replacement error = %v, want scheduling evidence context", err)
	}
	if strings.Contains(err.Error(), "migration journal") {
		t.Fatalf("scheduling evidence replacement error used migration context: %v", err)
	}
	stages, err := filepath.Glob(filepath.Join(base, ".private-scheduling-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 0 {
		t.Fatalf("scheduling evidence replacement leaked staged files: %v", stages)
	}
}
