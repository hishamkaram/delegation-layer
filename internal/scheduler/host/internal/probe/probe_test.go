package probe

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/installationfixture"
)

func TestInstallationObservationExcludesAccessTimeAndExecutableContents(t *testing.T) {
	path := installationfixture.InstalledRunner(t)
	baseline := observeInstallation([]installedFile{{path: path, role: "delegate_run"}}, os.Stat)
	if baseline.health.State != "available" {
		t.Fatal(baseline.health)
	}
	info := baseline.files[0].info
	if err := os.Chtimes(path, info.ModTime().Add(time.Hour), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	after := observeInstallation(baseline.files, os.Stat)
	if after.health.State != "available" {
		t.Fatalf("access time changed installation health: %+v", after.health)
	}
}

// Fake time keeps a busy host from expiring the observation limit: it advances
// only once every goroutine is blocked, and metadata reads never count as blocked.
func TestInstallationProbeRechecksCompletedPriorRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := installationfixture.InstalledRunner(t)
		probe := New(path, path, os.Stat)
		probe.files = observeInstallation(probe.files, os.Stat).files
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		release, sampled := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		var calls atomic.Int32
		probe.stat = func(selected string) (os.FileInfo, error) {
			info, err := os.Stat(selected)
			switch calls.Add(1) {
			case 1:
				cancel()
				<-release
			case 2:
				close(sampled)
			}
			return info, err
		}
		t.Cleanup(func() { Join[struct{}](probe, nil, nil) })
		t.Cleanup(unblock)
		prior := probe.Observe(ctx, false)
		if prior.State != "unknown" {
			t.Fatalf("interrupted request claimed completed health: %+v", prior)
		}
		unblock()
		hostgate.Receive(t, sampled) // Both prior metadata samples precede replacement.
		installationfixture.ChangeInstalledRunner(t, path, "replaced")
		current := probe.Observe(t.Context(), false)
		if current.State != "degraded" || current.Reason != "installation_changed" || calls.Load() != 4 {
			t.Fatalf("current request reused prior available result: %+v calls=%d", current, calls.Load())
		}
	})
}
