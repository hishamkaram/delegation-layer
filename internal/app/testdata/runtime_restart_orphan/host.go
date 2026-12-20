package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

type runtimeRestartOrphanFixtureHost struct{ infrastructurehost.Host }

func RuntimeRestartOrphanFixtureHost() infrastructure.EntryHost {
	return runtimeRestartOrphanFixtureHost{nativeInfrastructureHost()}
}

func (h runtimeRestartOrphanFixtureHost) PrepareRuntimeRestart(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, from infrastartup.StartupReference, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
	return h.Host.PrepareRuntimeRestart(ctx, operation, selected, from, runtimeRestartOrphanFixtureGuard{guards}, wait)
}

type runtimeRestartOrphanFixtureGuard struct{ infrastructure.ResidentGuards }

func (g runtimeRestartOrphanFixtureGuard) GuardPrivateGenerationCommit(ctx context.Context, root string, commit func() error) error {
	if err := g.ResidentGuards.GuardPrivateGenerationCommit(ctx, root, commit); err != nil {
		return err
	}
	marker := filepath.Join(root, ".fixture-restart-crash")
	requested, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(root, ".supervisor", "bootstrap.pending"))
	if err != nil {
		return err
	}
	var record struct {
		Restart *struct {
			From      string `json:"from"`
			Successor string `json:"successor"`
			Phase     string `json:"phase"`
			NewPID    int    `json:"new_pid"`
			NewStart  string `json:"new_process_start"`
		} `json:"runtime_restart"`
	}
	if err = json.Unmarshal(data, &record); err != nil {
		return err
	}
	if record.Restart == nil || record.Restart.Phase != "successor_accepted" || record.Restart.NewPID <= 0 {
		return nil
	}
	if record.Restart.From != string(requested) {
		return infraorigin.ErrIdentity
	}
	owner, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return err
	}
	witness := struct {
		From, Successor         string
		OwnerPID, DaemonPID     int
		OwnerStart, DaemonStart string
	}{record.Restart.From, record.Restart.Successor, owner.PID(), record.Restart.NewPID, owner.StartToken(), record.Restart.NewStart}
	encoded, err := json.Marshal(witness)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(root, ".fixture-restart-orphan"), encoded, 0o600); err != nil {
		return err
	}
	if err = os.Remove(marker); err != nil {
		return err
	}
	os.Exit(78)
	return errors.New("fixture self-exit returned")
}
