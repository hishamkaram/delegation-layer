package daemonpid

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func TestRuntimeRestartCLICleanupPIDRecordRequiresKnownBirth(t *testing.T) {
	reference, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pueue.pid")
	for _, data := range []string{fmt.Sprint(reference.PID() + 1), "0" + fmt.Sprint(reference.PID())} {
		if err = os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err = requireRuntimeRestartCLIPIDRecord(path, reference); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("unrelated or noncanonical PID supplied pending cleanup authority: %v", err)
		}
	}
	if err = os.WriteFile(path, []byte(fmt.Sprint(reference.PID())), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = requireRuntimeRestartCLIPIDRecord(path, processidentity.ProcessRef{}); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatal("PID record alone supplied pending cleanup authority")
	}
	if err = requireRuntimeRestartCLIPIDRecord(path, reference); err != nil {
		t.Fatalf("matching PID record rejected the independently known native birth: %v", err)
	}
}
