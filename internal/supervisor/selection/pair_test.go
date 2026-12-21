package selection

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/selectionfixture"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func continuationSelectionFixture(t *testing.T) (*taskfixture.HelperAdmissionFixture, supervisorref.SupervisorRef, supervisorconfig.AdmissionSelection) {
	t.Helper()
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	_, published, _ := selectionfixture.Recorded(t)
	published.ConfigPath = supervisorroot.ConfigPath(fixture.Store.Root)
	published.Endpoint = "unix:" + filepath.Join(fixture.Store.Root, "run", "socket")
	installationfixture.SelectionExecutable(t, published.ClientExecutable)
	installationfixture.SelectionExecutable(t, published.DaemonExecutable)
	installationfixture.WriteHistoricalSupervisorBinding(t, fixture.Store.Root, published)
	previous := published
	previous.ClientExecutable = filepath.Join(t.TempDir(), "historical", "pueue")
	previous.DaemonExecutable = filepath.Join(filepath.Dir(previous.ClientExecutable), "pueued")
	// This locator exercises selection only; it grants no publication or Start.
	source, err := supervisorbinding.NewSavedBindingSource(fixture.Store.RootID, infrabinding.SavedBindingTaskMetadata, strings.Repeat("a", 32), "", previous)
	if err != nil {
		t.Fatal(err)
	}
	return fixture, published, supervisorconfig.AdmissionSelection{SavedSupervisor: &previous, ContinuationSource: source}
}

func TestContinuationPairPrefersPublishedInstallation(t *testing.T) {
	fixture, published, selection := continuationSelectionFixture(t)
	client, daemon, err := AdmissionSupervisorExecutablePair(selection, fixture.Store.Root, supervisorconfig.AdmissionOptions{InitialExecutable: "/unavailable-invoking-install/pueue"})
	if err != nil || client != published.ClientExecutable || daemon != published.DaemonExecutable {
		t.Fatalf("published pair replaced: %q %q %v", client, daemon, err)
	}
}

func TestContinuationPairMissingPublishedMemberUsesSelectedInstallation(t *testing.T) {
	fixture, published, selection := continuationSelectionFixture(t)
	if err := os.Remove(published.DaemonExecutable); err != nil {
		t.Fatal(err)
	}
	client, daemon := installationfixture.InstalledPairFixture(t, "fixture client", "fixture daemon")
	actualClient, actualDaemon, err := AdmissionSupervisorExecutablePair(selection, fixture.Store.Root, supervisorconfig.AdmissionOptions{InitialExecutable: client})
	if err != nil || actualClient != client || actualDaemon != daemon {
		t.Fatalf("missing member fallback: %q %q %v", actualClient, actualDaemon, err)
	}
}

func TestContinuationPairCorruptPublicationRemainsFault(t *testing.T) {
	fixture, _, selection := continuationSelectionFixture(t)
	if err := os.WriteFile(filepath.Join(fixture.Store.Root, ".supervisor", "supervisor.identity.json"), []byte("invalid record"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, daemon, err := AdmissionSupervisorExecutablePair(selection, fixture.Store.Root, supervisorconfig.AdmissionOptions{})
	if err == nil || client != "" || daemon != "" {
		t.Fatalf("corrupt publication fell through: %q %q %v", client, daemon, err)
	}
}
