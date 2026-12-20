package installation_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	installclient "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/client"
	installlayout "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/internal/layout"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func TestAcceptedSupervisorPairKeepsDifferentlyNamedInstalledClient(t *testing.T) {
	directory := fixturepaths.CanonicalPath(t, t.TempDir())
	versioned := filepath.Join(directory, "pueue-4.0.4")
	planted, daemon := filepath.Join(directory, "pueue"), filepath.Join(directory, "pueued")
	for _, path := range []string{versioned, planted, daemon} {
		installationfixture.SelectionExecutable(t, path)
	}
	bin := t.TempDir()
	alias := filepath.Join(bin, "pueue")
	if err := os.Symlink(versioned, alias); err != nil {
		t.Fatal(err)
	}
	lookupFromPath := installation.ExecutableLookup{Environment: []string{"PATH=" + bin}}
	fromPath, err := installlayout.LookPath(lookupFromPath.Environment, "pueue")
	if err != nil || fromPath != alias {
		t.Fatalf("captured PATH alias=%q err=%v", fromPath, err)
	}
	selected, err := installclient.ResolveInstalledSupervisorClient(installation.ExecutableLookup{InitialExecutable: fromPath})
	if err != nil || selected != versioned {
		t.Fatalf("selected alias=%q err=%v", selected, err)
	}
	lookup := installation.ExecutableLookup{InitialExecutable: selected, AcceptedBootstrapPair: installation.BootstrapPair{Client: selected, Daemon: daemon}}
	client, actualDaemon, err := installation.ResolvePrivateSupervisorExecutables(lookup)
	if err != nil || client != versioned || actualDaemon != daemon {
		t.Fatalf("accepted client was reselected: %q %q %v", client, actualDaemon, err)
	}
	replacement := filepath.Join(directory, "different-native-client")
	installationfixture.SelectionExecutable(t, replacement)
	if err = os.Remove(versioned); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(replacement, versioned); err != nil {
		t.Fatal(err)
	}
	if _, _, err = installation.ResolvePrivateSupervisorExecutables(lookup); !errors.Is(err, installation.ErrSupervisorSelectionChanged) || !errors.Is(err, queueprotocol.ErrConfiguration) {
		t.Fatalf("accepted path retargeted: %v", err)
	}
}
