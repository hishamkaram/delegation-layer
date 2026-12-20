package pending

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type runtimeRestartCLICleanupBirth struct {
	PID   int    `json:"new_pid"`
	Start string `json:"new_process_start"`
}

type runtimeRestartCLICleanupReceipt struct {
	From      restartstate.RuntimeRestartReference `json:"from"`
	Binding   supervisorref.SupervisorRef          `json:"binding"`
	Phase     restartstate.RuntimeRestartPhase     `json:"phase"`
	Successor restartstate.RuntimeRestartReference `json:"successor"`
	OldPID    int                                  `json:"old_pid"`
	OldStart  string                               `json:"old_process_start"`
	runtimeRestartCLICleanupBirth
	Retired []runtimeRestartCLICleanupBirth `json:"retired_successors"`
}

// This narrow test witness never supplies journal authority. The control owner
// validates its complete enclosing record under the same actual bootstrap EX.
func Read(ctx context.Context, root, rootID string, startups []infrastartup.StartupReference) (runtimeRestartCLICleanupReceipt, error) {
	var envelope struct {
		SchemaVersion int                             `json:"schema_version"`
		Restart       runtimeRestartCLICleanupReceipt `json:"runtime_restart"`
	}
	path := filepath.Join(root, ".supervisor", "bootstrap.pending")
	data, err := os.ReadFile(path)
	if err != nil || len(data) > queueprotocol.MaxControlBytes {
		return envelope.Restart, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	if err = json.Unmarshal(data, &envelope); err != nil || envelope.SchemaVersion != task.SchemaVersion {
		return envelope.Restart, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	reference, err := infrarestart.ParseRuntimeRestartReference(string(envelope.Restart.From))
	if err != nil || reference.RootID != rootID || !slices.Contains(startups, reference.Startup) {
		return envelope.Restart, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	observed, err := restartview.Observe(ctx, root, envelope.Restart.From)
	if err != nil {
		return envelope.Restart, err
	}
	if !envelope.Restart.matchesObservation(observed) {
		return envelope.Restart, infraorigin.ErrIdentity
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, current) {
		return envelope.Restart, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return envelope.Restart, nil
}

func (r runtimeRestartCLICleanupReceipt) matchesObservation(observed restartstate.PrivateRuntimeRestartObservation) bool {
	return observed.Binding == r.Binding && observed.Phase == r.Phase && observed.Successor == r.Successor &&
		observed.SuccessorBirthRecorded == (r.PID != 0 && r.Start != "")
}

func (r runtimeRestartCLICleanupReceipt) ActiveBirth() (processidentity.ProcessRef, error) {
	switch r.Phase {
	case restartstate.RuntimeRestartRequested, restartstate.RuntimeRestartShutdownPending:
		return processidentity.NewProcessRef(r.OldPID, r.OldStart)
	case restartstate.RuntimeRestartSuccessorAccepted, restartstate.RuntimeRestartReady:
		if r.PID == 0 || r.Start == "" {
			return processidentity.ProcessRef{}, errors.New("pending runtime restart successor birth is unknown")
		}
		return processidentity.NewProcessRef(r.PID, r.Start)
	case restartstate.RuntimeRestartDaemonClosed:
		return processidentity.ProcessRef{}, nil
	default:
		return processidentity.ProcessRef{}, infraorigin.ErrIdentity
	}
}

func (r runtimeRestartCLICleanupReceipt) RequireHistoricalAbsence(ctx context.Context) error {
	if r.Phase == restartstate.RuntimeRestartRequested || r.Phase == restartstate.RuntimeRestartShutdownPending {
		return nil
	}
	births := append([]runtimeRestartCLICleanupBirth{{PID: r.OldPID, Start: r.OldStart}}, r.Retired...)
	for _, birth := range births {
		reference, err := processidentity.NewProcessRef(birth.PID, birth.Start)
		if err != nil {
			return err
		}
		if err = processwatch.WaitProcessAbsent(ctx, reference); err != nil {
			return err
		}
	}
	return nil
}
