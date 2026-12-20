package binding

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/selectionfixture"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
)

func TestResolveSavedSupervisorClientPreservesRecordedInstallation(t *testing.T) {
	root, saved, lookup := selectionfixture.Recorded(t)
	installationfixture.SelectionExecutable(t, saved.ClientExecutable)
	got, err := ResolveSavedSupervisorClient(root, saved, lookup)
	if err != nil || got != saved.ClientExecutable {
		t.Fatalf("recorded client=%q err=%v", got, err)
	}
	if _, err = os.Stat(saved.DaemonExecutable); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon fixture unexpectedly available: %v", err)
	}
}

func TestResolveSavedSupervisorClientSelectsInstalledRoleForLegacyCopy(t *testing.T) {
	root, saved, lookup := selectionfixture.Recorded(t)
	saved.ClientExecutable = filepath.Join(root, ".supervisor", "pueue-pair-"+strings.Repeat("e", 64), "pueue")
	installationfixture.SelectionExecutable(t, saved.ClientExecutable)
	installed := filepath.Join(filepath.Dir(lookup.InitialExecutable), "pueue")
	installationfixture.SelectionExecutable(t, installed)
	got, err := ResolveSavedSupervisorClient(root, saved, lookup)
	if err != nil || got != installed {
		t.Fatalf("installed client=%q err=%v", got, err)
	}
}

func TestResolveSavedSupervisorClientFallsBackOnlyForAbsence(t *testing.T) {
	root, saved, lookup := selectionfixture.Recorded(t)
	installed := filepath.Join(filepath.Dir(lookup.InitialExecutable), "pueue")
	installationfixture.SelectionExecutable(t, installed)
	got, err := ResolveSavedSupervisorClient(root, saved, lookup)
	if err != nil || got != installed {
		t.Fatalf("missing client fallback=%q err=%v", got, err)
	}
	if err = os.MkdirAll(saved.ClientExecutable, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err = ResolveSavedSupervisorClient(root, saved, lookup); err == nil || got != "" {
		t.Fatalf("invalid recorded member fell back: %q %v", got, err)
	}
}
