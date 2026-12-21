package maintenancefixture

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

type observation struct {
	callerErr  error
	launchErr  error
	executable string
	root       string
	requested  uint64
	err        error
}

type Probe struct {
	callerContext context.Context
	cancelCaller  context.CancelFunc
	launched      chan observation
}

func New(t *testing.T) *Probe {
	t.Helper()
	callerContext, cancelCaller := context.WithCancel(t.Context())
	t.Cleanup(cancelCaller)
	return &Probe{
		callerContext: callerContext,
		cancelCaller:  cancelCaller,
		launched:      make(chan observation, 1),
	}
}

func (probe *Probe) Client(t *testing.T, bound *pueue.Client) *pueue.Client {
	t.Helper()
	client, err := pueue.NewClient(bound.Binding(), pueue.Options{
		ObservationTimeout:          pueue.DefaultObservationTimeout,
		Environment:                 os.Environ(),
		SuccessfulCleanupAuthorizer: admissionterminalfixture.NewCleanup().AuthorizeSuccessfulCleanup,
		PrivateMaintenanceLauncher:  probe.Launch,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return client
}

func (probe *Probe) Launch(launchContext context.Context, executable, root string, _ []string) error {
	requested, readErr := readPrivateMaintenanceRequested(root)
	probe.cancelCaller()
	probe.launched <- observation{
		callerErr:  probe.callerContext.Err(),
		launchErr:  launchContext.Err(),
		executable: executable,
		root:       root,
		requested:  requested,
		err:        readErr,
	}
	return readErr
}

func readPrivateMaintenanceRequested(root string) (uint64, error) {
	data, err := os.ReadFile(filepath.Join(root, ".supervisor", "queue-maintenance.json"))
	if err != nil {
		return 0, err
	}
	var record struct {
		Requested uint64 `json:"requested"`
	}
	if err = json.Unmarshal(data, &record); err != nil {
		return 0, err
	}
	return record.Requested, nil
}

func (probe *Probe) Require(t *testing.T, wantRoot string) {
	t.Helper()
	select {
	case launch := <-probe.launched:
		if launch.err != nil {
			t.Fatal(launch.err)
		}
		if !errors.Is(launch.callerErr, context.Canceled) {
			t.Fatalf("publication caller context remained live at handoff: %v", launch.callerErr)
		}
		if launch.launchErr != nil {
			t.Fatalf("fresh maintenance launch context was already expired: %v", launch.launchErr)
		}
		if launch.root != wantRoot || launch.executable != "" {
			t.Fatalf("maintenance launch target executable=%q root=%q", launch.executable, launch.root)
		}
		if launch.requested == 0 {
			t.Fatal("maintenance launched before its generation was durable")
		}
	default:
		t.Fatal("accepted terminal observation did not hand off maintenance")
	}
}

func (probe *Probe) Context() context.Context { return probe.callerContext }
func (probe *Probe) Count() int               { return len(probe.launched) }
