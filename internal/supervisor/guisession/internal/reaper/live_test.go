package reaper_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/callerfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/reaper"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/launchd"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestReaperKeepsLiveAndInFlightRequests(t *testing.T) {
	launcher := &callerfixture.Launcher{}
	fixture := callerfixture.New(t, launcher)
	area, err := relay.OpenArea(fixture.Root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := area.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	bootID, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	stage := func(deadline time.Time) string {
		p := fixture.Params
		p.Deadline = deadline
		nonce, stageErr := relay.Stage(area, relay.Request{
			Version: relay.Version, Root: p.Root, RootID: p.RootID, UID: p.UID, BootID: bootID,
			DeadlineUnixNano: p.Deadline.UnixNano(), Context: p.Context,
			Initial: infrastartup.InitialOperation{Kind: infrastartup.InitialEnsureOwn},
		}, p.Environment, p.Runner)
		if stageErr != nil {
			t.Fatal(stageErr)
		}
		return nonce
	}
	expired := stage(time.Now().Add(-time.Second))
	inFlight := stage(time.Now().Add(time.Hour))
	live := stage(time.Now().Add(-time.Second))
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	callerfixture.WriteClaim(t, filepath.Join(fixture.Root, relay.AreaName, live), self)
	if err = reaper.ReapArea(t.Context(), area, launcher, time.Now()); err != nil {
		t.Fatal(err)
	}
	for nonce, kept := range map[string]bool{expired: false, inFlight: true, live: true} {
		_, statErr := os.Lstat(filepath.Join(fixture.Root, relay.AreaName, nonce))
		if (statErr == nil) != kept {
			t.Fatalf("%s kept=%t stat %v", nonce, kept, statErr)
		}
	}
	if !slices.Equal(launcher.Removed, []string{launchd.Label(expired)}) {
		t.Fatalf("withdrew %v", launcher.Removed)
	}
}
