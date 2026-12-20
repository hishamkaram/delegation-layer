package control_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestControlRuntimeColdAdmissionRequiresIndependentAuthority(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	runtime := supervisorcontrol.ControlRuntime{}
	if client, err := runtime.PreparePrivateAdmission(t.Context(), store); client != nil || !errors.Is(err, supervisorcontrol.ErrInfrastructureAuthorityUnavailable) {
		t.Fatalf("missing authority entered local preparation: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(store.Root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cold probe created private supervisor state: %v", err)
	}
}

func TestControlRuntimePreparationReplyNeverReplacesReadyProof(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	calls := 0
	runtime := supervisorcontrol.ControlRuntime{Lookup: controlRoutingLookup(t), Routing: controlfixture.ControlRoutingFunc(func(ctx context.Context, borrowed *taskdir.Store) (infradisposition.Disposition, error) {
		calls++
		if borrowed != store {
			return infradisposition.Disposition{}, errors.New("borrowed store replaced")
		}
		if _, finite := ctx.Deadline(); !finite {
			return infradisposition.Disposition{}, errors.New("routing has no finite deadline")
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	})}
	if client, err := runtime.PreparePrivateAdmission(t.Context(), store); client != nil || !errors.Is(err, supervisorcontrol.ErrInfrastructureAuthorityUnavailable) || calls != 1 {
		t.Fatalf("reply became readiness or triggered retry: calls=%d err=%v", calls, err)
	}
}

func TestControlRuntimeUnknownContactIsPreservedWithoutRetry(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	unknown := errors.New("unknown preparation outcome")
	calls := 0
	runtime := supervisorcontrol.ControlRuntime{Lookup: controlRoutingLookup(t), Routing: controlfixture.ControlRoutingFunc(func(context.Context, *taskdir.Store) (infradisposition.Disposition, error) {
		calls++
		return infradisposition.Disposition{}, unknown
	})}
	if client, err := runtime.PreparePrivateAdmission(t.Context(), store); client != nil || !errors.Is(err, unknown) || calls != 1 {
		t.Fatalf("unknown outcome lost or replayed: calls=%d err=%v", calls, err)
	}
	if _, err := os.Lstat(filepath.Join(store.Root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unknown outcome started local preparation: %v", err)
	}
}

func TestControlRuntimeRefusesReplacedBorrowedRootAfterContact(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	original := store.Root + "-original"
	defer func() {
		if _, err := os.Stat(original); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				t.Error(err)
			}
			return
		}
		if err := os.RemoveAll(store.Root); err != nil {
			t.Error(err)
			return
		}
		if err := os.Rename(original, store.Root); err != nil {
			t.Error(err)
		}
	}()
	runtime := supervisorcontrol.ControlRuntime{Lookup: controlRoutingLookup(t), Routing: controlfixture.ControlRoutingFunc(func(context.Context, *taskdir.Store) (infradisposition.Disposition, error) {
		if err := os.Rename(store.Root, original); err != nil {
			return infradisposition.Disposition{}, err
		}
		if err := os.Mkdir(store.Root, 0o700); err != nil {
			return infradisposition.Disposition{}, err
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	})}
	if client, err := runtime.PreparePrivateAdmission(t.Context(), store); client != nil || err == nil {
		t.Fatal("replaced borrowed root accepted")
	}
}

// Routing requires an actual selected installed role, even when the resident
// reply cannot prove readiness. Authored finite scripts own no daemon work.
func controlRoutingLookup(t *testing.T) installation.ExecutableLookup {
	t.Helper()
	client, _ := installationfixture.InstalledPairFixture(t, controlfixture.ParentMigrationClient, "#!/bin/sh\nexit 64\n")
	return installation.ExecutableLookup{InitialExecutable: client}
}
