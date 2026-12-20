package runnermigration

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
)

func TestManagedRunnerMigrationRejectsMixedExecutableRepresentations(t *testing.T) {
	record := Record{
		SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("a", 32),
		TaskID: strings.Repeat("b", 32), SpecSHA256: strings.Repeat("c", 64), MetaSHA256: strings.Repeat("d", 64),
		RunnerExecutable: filepath.Join(t.TempDir(), "delegate-run"), ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
	}
	if err := Validate(record); err != nil {
		t.Fatal(err)
	}
	for _, identity := range []execidentity.ExecutableIdentity{"", execidentity.ExecutableIdentityInstalledPathV1, "unknown"} {
		invalid := record
		invalid.ExecutableIdentity = identity
		if identity == execidentity.ExecutableIdentityInstalledPathV1 {
			invalid.RunnerSHA256 = strings.Repeat("a", 64)
		}
		if err := Validate(invalid); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("invalid receipt identity %q accepted: %v", identity, err)
		}
	}
}
