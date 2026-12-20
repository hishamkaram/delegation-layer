package control_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type restartControlRouting struct {
	controlfixture.ControlRoutingFunc
	restart func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrarestart.RuntimeRestartReference) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error)
}

func (r restartControlRouting) RestartOwn(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, from infrarestart.RuntimeRestartReference) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
	return r.restart(ctx, store, selected, from)
}

func controlRestartReference(store *taskdir.Store) infrarestart.RuntimeRestartReference {
	// Correlation data only; these tests grant no native startup authority.
	return infrarestart.RuntimeRestartReference{RootID: store.RootID, Startup: infrastartup.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64),
	}}
}

func TestControlRuntimeRestartRequiresDedicatedAuthority(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	runtime := supervisorcontrol.ControlRuntime{Routing: controlfixture.ControlRoutingFunc(nil)}
	if _, _, err := runtime.RestartOwn(t.Context(), store, controlRestartReference(store)); !errors.Is(err, supervisorcontrol.ErrInfrastructureAuthorityUnavailable) {
		t.Fatalf("ordinary routing became restart authority: %v", err)
	}
	from := controlRestartReference(store)
	from.RootID = strings.Repeat("c", 32)
	if _, _, err := runtime.RestartOwn(t.Context(), store, from); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("foreign root reached routing or executable selection: %v", err)
	}
}

func TestControlRuntimeRestartPreservesUnknownContactWithoutRetry(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	from := controlRestartReference(store)
	unknown := errors.New("restart contact unknown")
	calls := 0
	routing := restartControlRouting{restart: func(ctx context.Context, borrowed *taskdir.Store, selected infralaunch.LaunchContext, observed infrarestart.RuntimeRestartReference) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
		calls++
		if borrowed != store || observed != from || selected.RootID != from.RootID {
			t.Fatal("restart changed target, subject or borrowed store")
		}
		if _, finite := ctx.Deadline(); !finite {
			t.Fatal("restart lost finite control deadline")
		}
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{From: from.Startup, Phase: infrarestart.RuntimeRestartDaemonClosed}, unknown
	}}
	runtime := supervisorcontrol.ControlRuntime{Routing: routing, Lookup: controlRoutingLookup(t)}
	_, report, err := runtime.RestartOwn(t.Context(), store, from)
	if !errors.Is(err, unknown) || calls != 1 || report.Phase != infrarestart.RuntimeRestartDaemonClosed {
		t.Fatalf("uncertain contact replayed or lost observation: calls%d report%+v err%v", calls, report, err)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uncertain contact entered local bootstrap: %v", err)
	}
}

func TestControlRuntimeRestartRejectsPrematureReadiness(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	from := controlRestartReference(store)
	routing := restartControlRouting{restart: func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrarestart.RuntimeRestartReference) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
		return infradisposition.Disposition{Kind: infradisposition.DispositionStarted}, infrarestart.RuntimeRestartReport{From: from.Startup, Phase: infrarestart.RuntimeRestartDaemonClosed}, nil
	}}
	runtime := supervisorcontrol.ControlRuntime{Routing: routing, Lookup: controlRoutingLookup(t)}
	disposition, report, err := runtime.RestartOwn(t.Context(), store, from)
	if !errors.Is(err, infraorigin.ErrIdentity) || disposition != (infradisposition.Disposition{}) || report != (infrarestart.RuntimeRestartReport{}) {
		t.Fatalf("non-ready reply became readiness: %+v %+v %v", disposition, report, err)
	}
}
