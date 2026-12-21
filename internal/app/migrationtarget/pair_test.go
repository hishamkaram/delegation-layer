package migrationtarget_test

import (
	"errors"
	"maps"
	"path/filepath"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	storefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
)

// This finite effects fixture owns only call observations. Domain fixtures
// separately prove canonical record checks and the authenticated stop protocol.
func TestManualMigrationUsesAcceptedPairWithoutInstallationDiscovery(t *testing.T) {
	root := inspectionfixture.NewInspectionStore(t).Root
	accepted := installation.BootstrapPair{
		Client: filepath.Join(root, "accepted", "pueue"),
		Daemon: filepath.Join(root, "accepted", "pueued"),
	}
	lookup := installation.ExecutableLookup{
		InitialExecutable: filepath.Join(root, "unavailable-installation", "delegate"),
		Environment:       []string{}, AcceptedBootstrapPair: accepted,
	}
	before := storefixture.SnapshotStore(t, root)
	client, daemon, err := migrationtarget.Pair(lookup)
	if err != nil || client != accepted.Client || daemon != accepted.Daemon {
		t.Fatalf("resident rediscovered installation instead of accepted pair: %s %s %v", client, daemon, err)
	}
	if after := storefixture.SnapshotStore(t, root); !maps.Equal(before, after) {
		t.Fatal("accepted pair selection prepared target state")
	}
}

func TestManualMigrationRejectsPartialAcceptedPairWithoutFallback(t *testing.T) {
	root := inspectionfixture.NewInspectionStore(t).Root
	for _, accepted := range []installation.BootstrapPair{
		{Client: filepath.Join(root, "client")},
		{Daemon: filepath.Join(root, "daemon")},
		{Client: "relative-client", Daemon: filepath.Join(root, "daemon")},
	} {
		_, _, err := migrationtarget.Pair(installation.ExecutableLookup{AcceptedBootstrapPair: accepted})
		if !errors.Is(err, queueprotocol.ErrConfiguration) {
			t.Fatalf("invalid accepted pair fell back to discovery: %v", err)
		}
	}
}

func TestManualMigrationCLIStillSelectsCurrentInstallation(t *testing.T) {
	bundle := fixturepaths.CanonicalTempDir(t)
	client, daemon := filepath.Join(bundle, "pueue"), filepath.Join(bundle, "pueued")
	execfixture.WriteExecutable(t, client, "#!/bin/sh\nexit 0\n")
	execfixture.WriteExecutable(t, daemon, "#!/bin/sh\nexit 0\n")
	selectedClient, selectedDaemon, err := migrationtarget.Pair(installation.ExecutableLookup{InitialExecutable: client, Environment: []string{}})
	if err != nil || selectedClient != client || selectedDaemon != daemon {
		t.Fatalf("CLI migration changed installation selection: %s %s %v", selectedClient, selectedDaemon, err)
	}
}
