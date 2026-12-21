package infrastructure

import (
	"context"
	"errors"
	"net"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/upgradecheck"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

// UpgradeHost is an optional port owned by the infrastructure consumer. Trusted
// app composition owns eligibility, canonical Drain transitions and filesystem
// support validation after the authenticated explicit action. The server owns
// authentication and the initial gate, and never supplies transition policy.
// Handled pending/refusal/timeout is encoded in Outcome with nil error. Any
// nonnil error is an unhandled or cleanup fault: the server forces UpgradeFault
// while preserving a valid progress report and the complete private error graph.
type UpgradeHost interface {
	UpgradeOwnRoot(context.Context, Operation, infralaunch.LaunchContext, infraupgrade.UpgradeRequest, ResidentGuards, DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error)
}

func (s *ownerServer) prepareUpgradePreflight(ctx context.Context) (resultErr error) {
	defer func() { s.completeUpgradePreflight(resultErr) }()
	if ctx == nil {
		return os.ErrInvalid
	}
	deadline, err := infraprotocol.CanonicalStartupTime(s.entry.operation.Intent().Deadline)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if _, _, _, _, err = s.readResident(bounded); err != nil {
		return err
	}
	_, _, err = resolveSelectedContext(bounded, s.journal, s.entry.operation.defaultContextReference(), infralaunch.LaunchContextReference{})
	return err
}

// The initial completion mutex/channel is shared, but its result domains are
// disjoint. Preflight never creates a legacy outcome or terminal handoff.
func (s *ownerServer) completeUpgradePreflight(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upgradePreflight = upgradecheck.Explicit(err)
	s.preflightError = err
	s.result.CompletePreflight()
}

func (s *ownerServer) observeUpgradePreflight() infraupgrade.UpgradePreflight {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.result.Completed() {
		return infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPending}
	}
	if s.entry.operation.Intent().Inputs.Initial.Kind == infrastartup.InitialUpgradePreflight {
		return s.upgradePreflight
	}
	result := s.result.Read()
	return upgradecheck.Initial(result.Outcome, result.Cause)
}

func (s *ownerServer) handleUpgradeConnection(parent context.Context, connection *net.UnixConn, request ownerframe.OwnerUpgradeRequest) {
	ctx, cancel, err := contactio.Context(parent, request.AuthenticationRequest())
	if err != nil {
		s.connectionFault(err)
		return
	}
	defer cancel()
	deadline, _ := ctx.Deadline() // The shared context constructor requires one.
	if err = s.setRequestDeadline(connection, deadline); err != nil {
		s.connectionFault(err)
		return
	}
	intent, assumption, publication, operation, err := s.readResident(ctx)
	if err == nil {
		err = peerauth.Request(ctx, connection, intent, assumption, publication, request.AuthenticationRequest())
	}
	if err != nil {
		s.connectionFault(err)
		return
	}
	selected, _, err := resolveSelectedContext(ctx, s.journal, operation.defaultContextReference(), request.Request.Context)
	if err != nil {
		s.writeUpgradeReply(connection, request, infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeRefused, Preflight: s.observeUpgradePreflight(), ReasonCode: "upgrade_context_invalid"})
		return
	}
	action := ownerframe.OwnerEnsureOwn
	if request.Request.Action == infraupgrade.UpgradeStatus {
		action = ownerframe.OwnerStatus
	}
	if err = s.admitConnection(connection, action); err != nil {
		s.writeUpgradeReply(connection, request, infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeBusy, Preflight: s.observeUpgradePreflight(), ReasonCode: "owner_busy"})
		return
	}
	outcome := s.executeUpgrade(ctx, operation, selected, request.Request)
	s.writeUpgradeReply(connection, request, outcome)
}

func (s *ownerServer) writeUpgradeReply(connection *net.UnixConn, request ownerframe.OwnerUpgradeRequest, outcome infraupgrade.UpgradeOutcome) {
	if err := ownerframe.WriteOwnerFrame(connection, ownerframe.UpgradeReply(request, outcome)); err != nil {
		s.connectionFault(err)
	}
}

func (s *ownerServer) executeUpgrade(ctx context.Context, operation Operation, selected infralaunch.LaunchContext, request infraupgrade.UpgradeRequest) infraupgrade.UpgradeOutcome {
	preflight := s.observeUpgradePreflight()
	outcome := upgradecheck.Outcome(preflight)
	if outcome.Condition != infraupgrade.UpgradeOK {
		return outcome
	}
	host, supported := s.host.(UpgradeHost)
	if !supported {
		outcome.Condition, outcome.ReasonCode = infraupgrade.UpgradeUnsupported, "owner_upgrade_unsupported"
		return outcome
	}
	if request.Action == infraupgrade.UpgradeStatus {
		return outcome
	}
	s.mu.Lock()
	reconciling := s.restarts.Active() || s.result.Terminal()
	s.mu.Unlock()
	if reconciling {
		outcome.Condition, outcome.ReasonCode = infraupgrade.UpgradePending, "owner_reconciliation_pending"
		return outcome
	}
	result, err := host.UpgradeOwnRoot(ctx, operation, selected.Clone(), request, s.entry.grant, s.waits)
	if result.Preflight == (infraupgrade.UpgradePreflight{}) {
		result.Preflight = preflight
	}
	if err != nil {
		result.Condition = infraupgrade.UpgradeFault
		result.FailureFact = infraupgrade.FailureFact(err)
	}
	if invalid := infraupgrade.ValidateUpgradeHostOutcome(result, preflight, request); invalid != nil {
		s.connectionFault(errors.Join(err, invalid))
		outcome.Condition, outcome.ReasonCode = infraupgrade.UpgradeFault, "upgrade_host_outcome_invalid"
		return outcome
	}
	if err != nil {
		s.connectionFault(err)
	}
	return result
}
