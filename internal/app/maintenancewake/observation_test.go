package maintenancewake_test

import (
	"path/filepath"
	"strings"
	"testing"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/maintenancewake"
	wakefixture "github.com/hishamkaram/delegation-layer/internal/app/maintenancewake/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// TestPrivateTaskObservationRefusesUnavailableAndMalformedBindings: a saved
// private binding whose supervisor is unavailable never falls back to the
// external synchronous release; its proven remaining release persists a full
// wake. A malformed saved binding classifies nothing and releases nothing.
func TestPrivateTaskObservationRefusesUnavailableAndMalformedBindings(t *testing.T) {
	store, unplaced, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, unplaced)
	observer := maintenancewake.NewObserver(store.Root, pueue.Options{}, installation.ExecutableLookup{}, nil)
	wakefixture.MakeBase(t, store.Root)
	td, registration := custodyfixture.NewPlaced(t, store, strings.Repeat("d", 32), supervisorroot.ConfigPath(store.Root), lifetimerecord.LifetimeTerminationCompleted)
	before := wakefixture.Read(t, store.Root)
	if err := observer.ObserveTask(t.Context(), td); err != nil {
		t.Fatal(err)
	}
	if !custodyfixture.Pending(t, registration) {
		t.Fatal("an unavailable private binding fell back to synchronous release")
	}
	wakefixture.RequireFull(t, store.Root, before)

	malformed, malformedRegistration := custodyfixture.NewPlaced(t, store, strings.Repeat("e", 32), "/tmp/app-pueue.yml", lifetimerecord.LifetimeTerminationCompleted)
	testfile.Write(t, filepath.Join(malformed.Dir, "meta.json"), []byte("{"))
	if err := observer.ObserveTask(t.Context(), malformed); err == nil {
		t.Fatal("a malformed saved binding was classified")
	}
	if !custodyfixture.Pending(t, malformedRegistration) {
		t.Fatal("a malformed saved binding fell back to external release")
	}
}
