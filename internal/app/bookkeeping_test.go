package app

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
)

func TestRuntimeRestartCLICleanupBookkeepingSurvivesFailedPreflight(t *testing.T) {
	fixture := newPressureServer(t)
	fixture.start(t)
	nativecli.BookkeepingSurvivesFailedPreflight(t, fixture.destination.Store)
}

func TestRuntimeRestartCLICleanupRefusesUnpublishedOwner(t *testing.T) {
	fixture := newPressureServer(t)
	nativecli.RefusesUnpublishedOwner(t, fixture.destination.Store)
}

func TestRuntimeRestartCLICleanupRefreshesNonemptyHistory(t *testing.T) {
	fixture := newPressureServer(t)
	fixture.start(t)
	nativecli.RefreshesNonemptyHistory(t, fixture.destination.Store)
}

func TestRuntimeRestartCLICleanupRetainsOpenTasksAndExactOwner(t *testing.T) {
	fixture := newPressureServer(t)
	fixture.start(t)
	nativecli.RetainsOpenTasksAndExactOwner(t, fixture.destination.Store)
}
