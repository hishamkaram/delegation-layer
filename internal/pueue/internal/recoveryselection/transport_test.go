package recoveryselection

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestSelectRecoveryDaemonKeepsRecordedInstalledPathAfterCompatibleUpdate(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	savedPath, fallbackPath := filepath.Join(base, "saved-pueued"), filepath.Join(base, "current-pueued")
	supervisorfixture.WriteExecutable(t, savedPath, "#!/bin/sh\nexit 0\n")
	supervisorfixture.WriteExecutable(t, fallbackPath, "#!/bin/sh\nexit 0\n")
	saved := supervisorref.SupervisorRef{ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, DaemonExecutable: savedPath}
	supervisorfixture.WriteExecutable(t, savedPath, "#!/bin/sh\n# compatible installed update\nexit 0\n")
	got, err := Daemon(saved, fallbackPath)
	if err != nil || got != savedPath {
		t.Fatalf("recorded daemon selection = %q, %v", got, err)
	}
	if err = os.Remove(savedPath); err != nil {
		t.Fatal(err)
	}
	got, err = Daemon(saved, fallbackPath)
	if err != nil || got != fallbackPath {
		t.Fatalf("absent recorded daemon fallback = %q, %v", got, err)
	}
	if err = os.Mkdir(savedPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = Daemon(saved, fallbackPath); err == nil {
		t.Fatal("invalid recorded role silently fell back")
	}
}
