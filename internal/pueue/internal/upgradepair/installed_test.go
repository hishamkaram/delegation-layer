package upgradepair

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
)

func TestMissingUpgradeExecutableNamesRoleAndPath(t *testing.T) {
	for _, role := range []string{"selected_client", "selected_daemon"} {
		t.Run(role, func(t *testing.T) {
			dir := testsupport.CanonicalTemp(t)
			client, daemon := filepath.Join(dir, "pueue"), filepath.Join(dir, "pueued")
			for _, path := range []string{client, daemon} {
				if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			missing := client
			if role == "selected_daemon" {
				missing = daemon
			}
			if err := os.Remove(missing); err != nil {
				t.Fatal(err)
			}
			err := Validate(drainrecord.Pair{ClientExecutable: client, DaemonExecutable: daemon})
			var fact *controlfact.ControlFactError
			if !errors.As(err, &fact) || !errors.Is(err, os.ErrNotExist) || fact.ResourceID != role || fact.Name != missing || fact.ReasonCode != "installation_missing" {
				t.Fatalf("missing executable fact = %+v, err %v", fact, err)
			}
		})
	}
}
