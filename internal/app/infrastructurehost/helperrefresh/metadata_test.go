package helperrefresh_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/helperrefresh"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func TestManualMigrationHelperMetadataFaultsDoNotRefresh(t *testing.T) {
	base := supervisorfixturepaths.CanonicalTempDir(t)
	plain := filepath.Join(base, "non-executable")
	if err := os.WriteFile(plain, []byte("present file"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		path string
		want error
	}{
		{"present non-executable", plain, queueprotocol.ErrConfiguration},
		{"ENOTDIR", filepath.Join(plain, "delegate-run"), syscall.ENOTDIR},
		{"invalid selected path", "relative-runner", queueprotocol.ErrConfiguration},
	} {
		t.Run(test.name, func(t *testing.T) {
			effects, owner := newManualMigrationEffects(t)
			effects.artifacts[owner.Owner] = infrastartup.Artifacts{Runner: test.path}
			_, err := helperrefresh.Request(t.Context(), infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}, owner, effects)
			if !errors.Is(err, test.want) || len(effects.calls) != 1 || effects.calls[0] != "read:1" {
				t.Fatalf("unproven helper absence released the owner: calls=%v err=%v", effects.calls, err)
			}
		})
	}
}
