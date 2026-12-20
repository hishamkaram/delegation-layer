package maintenancewake

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	wakefixture "github.com/hishamkaram/delegation-layer/internal/app/maintenancewake/testsupport"
)

// TestGuardianCustodyRecoveryOutlivesExhaustedReleaseContext: a release that
// exhausted or cancelled its context still leaves a durable full wake.
func TestGuardianCustodyRecoveryOutlivesExhaustedReleaseContext(t *testing.T) {
	exhausted := map[string]func() context.Context{
		"canceled": func() context.Context {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return ctx
		},
		"deadline exceeded": func() context.Context {
			ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			t.Cleanup(cancel)
			return ctx
		},
	}
	for name, release := range exhausted {
		t.Run(name, func(t *testing.T) {
			// The private journal refuses symlinked ancestors, and TempDir is
			// not canonical where the temporary root is an alias (macOS /var).
			parent, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(parent, "state")
			if err = os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			wakefixture.MakeBase(t, root)
			ctx := release()
			if ctx.Err() == nil {
				t.Fatal("fixture release context is still live")
			}
			if err = requestPrivateFullMaintenanceWake(ctx, root); err != nil {
				t.Errorf("recovery request after an exhausted release: %v", err)
			}
			wakefixture.RequireFull(t, root, wakefixture.Wake{})
		})
	}
}

// TestPrivateObserverWakeOutlivesExhaustedObservationContext: a positive hint
// whose row observation exhausted or cancelled the observer's context still
// leaves a durable full wake.
func TestPrivateObserverWakeOutlivesExhaustedObservationContext(t *testing.T) {
	exhausted := map[string]func() context.Context{
		"canceled": func() context.Context {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return ctx
		},
		"deadline exceeded": func() context.Context {
			ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			t.Cleanup(cancel)
			return ctx
		},
	}
	for name, observation := range exhausted {
		t.Run(name, func(t *testing.T) {
			// The private journal refuses symlinked ancestors, and TempDir is
			// not canonical where the temporary root is an alias (macOS /var).
			parent, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(parent, "state")
			if err = os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			wakefixture.MakeBase(t, root)
			ctx := observation()
			if ctx.Err() == nil {
				t.Fatal("fixture observation context is still live")
			}
			if err = (Observer{root: root}).requestMaintenance(ctx, nil); err != nil {
				t.Errorf("maintenance request after an exhausted observation: %v", err)
			}
			wakefixture.RequireFull(t, root, wakefixture.Wake{})
		})
	}
}
