package pueue

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/upgradepair"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ReadPrivateUpgradeDiagnostic uses the existing bootstrap lock without
// creating it. A changed operation or root invalidates the whole observation.
func ReadPrivateUpgradeDiagnostic(ctx context.Context, root taskdir.RootPin, expected upgradestate.PrivateUpgradeObservation) (diagnostic upgradediagnostic.Diagnostic, resultErr error) {
	diagnostic = upgradediagnostic.Unknown()
	resultErr = WithExistingBootstrapLockContext(ctx, root.Root(), func(locked context.Context) error {
		var err error
		_, diagnostic, err = readPrivateUpgradeDiagnosticSubjectWithLock(locked, root, expected)
		return err
	})
	upgradediagnostic.InvalidateOnError(&diagnostic, resultErr)
	return diagnostic, resultErr
}

// ReadPrivateUpgradeDiagnosticWithLock shares the ordinary diagnostic's exact
// canonical read. The caller must retain the existing bootstrap EX throughout.
func ReadPrivateUpgradeDiagnosticWithLock(ctx context.Context, root taskdir.RootPin, expected upgradestate.PrivateUpgradeObservation) (diagnostic upgradediagnostic.Diagnostic, resultErr error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return upgradediagnostic.Unknown(), err
	}
	_, diagnostic, resultErr = readPrivateUpgradeDiagnosticSubjectWithLock(ctx, root, expected)
	return diagnostic, resultErr
}

func ReadPrivateUpgradePredecessorSubjectWithLock(ctx context.Context, root taskdir.RootPin, expected upgradestate.PrivateUpgradeObservation) (upgradediagnostic.PredecessorSubject, error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return upgradediagnostic.PredecessorSubject{Diagnostic: upgradediagnostic.Unknown()}, err
	}
	drain, diagnostic, err := readPrivateUpgradeDiagnosticSubjectWithLock(ctx, root, expected)
	if err != nil {
		return upgradediagnostic.PredecessorSubject{Diagnostic: diagnostic}, err
	}
	return upgradediagnostic.PredecessorSubject{Observation: drain.Observation(), Diagnostic: diagnostic, ClientExecutable: drain.SelectedPair.ClientExecutable, DaemonExecutable: drain.SelectedPair.DaemonExecutable}, nil
}

// PrivateUpgradePredecessorTransportSource describes only the transport that
// the canonical predecessor constructor selected for this current observation.
type PrivateUpgradePredecessorTransportSource string

const (
	PrivateUpgradePredecessorRecordedPrimary PrivateUpgradePredecessorTransportSource = "recorded_primary"
	PrivateUpgradePredecessorValidatedAlias  PrivateUpgradePredecessorTransportSource = "validated_predecessor_alias"
)

type PrivateUpgradePredecessorTransportObservation struct {
	TransportSource PrivateUpgradePredecessorTransportSource
	NotReadyReason  PrivateSavedProbeNotReadyReason
}

// ObservePrivateUpgradePredecessorTransportWithLock borrows the exact Core
// predecessor transport. The trusted caller supplies the canonical, eligible
// subject read under this same existing EX, then rechecks it after closing the
// borrowed client. No generation/config/alias repair or lifecycle work occurs.
func ObservePrivateUpgradePredecessorTransportWithLock(ctx context.Context, root taskdir.RootPin, subject upgradediagnostic.PredecessorSubject, options Options) (*Client, PrivateUpgradePredecessorTransportObservation, error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return nil, PrivateUpgradePredecessorTransportObservation{}, err
	}
	probeContext, cancel, options, err := privateProbeOptions(ctx, options)
	if err != nil {
		return nil, PrivateUpgradePredecessorTransportObservation{}, err
	}
	defer cancel()
	if err = controlpin.Check(probeContext, root); err != nil {
		return nil, PrivateUpgradePredecessorTransportObservation{}, err
	}
	client, err := bindRecordedPredecessorTransport(probeContext, root.Root(), subject.Observation.Predecessor, options)
	if err != nil {
		return nil, PrivateUpgradePredecessorTransportObservation{}, err
	}
	source, err := observedPredecessorTransportSource(root.Root(), client)
	if client.Binding() != subject.Observation.Predecessor {
		err = prooferr.Classify(protocol.ErrBinding, err)
	}
	var endpoint PrivateEndpointObservation
	endpointObserved := err == nil
	if endpointObserved {
		endpoint, err = client.ObservePrivateEndpoint(probeContext)
	}
	observed := privateSavedProbeObservation{client: client, ready: endpoint.ready(), endpoint: endpoint, reason: savedProbeEndpointReason(endpoint)}
	client, reason, err := finishSavedPrivateMaintenanceProbe(subject.Observation.Predecessor, observed, err)
	if err != nil {
		metadata := PrivateUpgradePredecessorTransportObservation{}
		if endpointObserved && source != "" && prooferr.AllErrorCauses(err, func(leaf error) bool { return prooferr.ExactCause(leaf, protocol.ErrBinding) }) {
			metadata.TransportSource = source
		}
		return nil, metadata, err
	}
	return client, PrivateUpgradePredecessorTransportObservation{TransportSource: source, NotReadyReason: reason}, nil
}

func observedPredecessorTransportSource(root string, client *Client) (PrivateUpgradePredecessorTransportSource, error) {
	// bindRecordedPredecessorTransport has only two config branches: recorded
	// primary, or its validated exact recovery alias. This reports that completed
	// selection, not shutdown provenance or permission inferred from a pathname.
	switch client.RuntimeBinding().ConfigPath {
	case client.Binding().ConfigPath:
		return PrivateUpgradePredecessorRecordedPrimary, nil
	case recoverybinding.ConfigPath(root):
		return PrivateUpgradePredecessorValidatedAlias, nil
	default:
		return "", protocol.ErrBinding
	}
}

func readPrivateUpgradeDiagnosticSubjectWithLock(ctx context.Context, root taskdir.RootPin, expected upgradestate.PrivateUpgradeObservation) (drain drainrecord.Record, diagnostic upgradediagnostic.Diagnostic, resultErr error) {
	diagnostic = upgradediagnostic.Unknown()
	defer func() { upgradediagnostic.InvalidateOnError(&diagnostic, resultErr) }()
	if err := controlpin.Check(ctx, root); err != nil {
		diagnostic.Fault = upgradediagnostic.RootUnverified
		return drain, diagnostic, err
	}
	var found bool
	var err error
	drain, found, err = drainread.Read(root, expected.OperationID)
	if prooferr.DecisionIs(err, upgradestate.ErrPrivateUpgradeOperation) || err == nil && (!found || drain.Observation() != expected) {
		diagnostic.Fault = upgradediagnostic.OperationChanged
		return drain, diagnostic, upgradestate.ErrPrivateUpgradeOperation
	}
	if err != nil {
		diagnostic.Fault = upgradediagnostic.OperationUnreadable
		return drain, diagnostic, err
	}
	observed, observeErr := readUpgradeDiagnosticWithLock(ctx, root, drain)
	if err = controlpin.Check(ctx, root); err != nil {
		diagnostic.Fault = upgradediagnostic.RootUnverified
		return drain, diagnostic, errors.Join(observeErr, err)
	}
	return drain, observed, observeErr
}

func readUpgradeDiagnosticWithLock(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record) (upgradediagnostic.Diagnostic, error) {
	migration, err := observePrivateUpgradeMigrationWithLock(ctx, root, drain.Observation(), true)
	pair, pairErr := upgradepair.Observe(drain.SelectedPair)
	predecessor := upgradediagnostic.Birth(drain.PredecessorStart.Accepted(), drain.PredecessorStart.PID > 0)
	return upgradediagnostic.Project(predecessor, migration, err, pair, pairErr)
}

// ObservePrivateUpgradeStartStageWithLock reads the canonical current or exact
// upgrade and the stage of its successor Start. The caller owns retirement
// policy: SuccessorStartAccepted is an unfinished Start, including unknown
// birth; CompletionRecorded is a validated Start whose canonical cleanup tail
// is still retained. A completed or absent upgrade reports no stage. The
// actual bootstrap EX keeps these reads in one canonical transition scope.
func ObservePrivateUpgradeStartStageWithLock(ctx context.Context, root taskdir.RootPin, operation upgradestate.UpgradeOperationID) (observed upgradestate.PrivateUpgradeObservation, stage upgradediagnostic.MigrationStage, resultErr error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return observed, "", err
	}
	defer func() { resultErr = errors.Join(resultErr, controlpin.Check(ctx, root)) }()
	var found bool
	observed, found, resultErr = upgradeview.Observe(ctx, root, operation)
	if resultErr != nil || observed.Completed {
		return observed, "", resultErr
	}
	if operation != "" && !found {
		return observed, "", upgradestate.ErrPrivateUpgradeNotRetained
	}
	migration, err := observePrivateUpgradeMigrationWithLock(ctx, root, observed, found)
	return observed, migration.Stage, err
}

// This is the common canonical migration read for refresh eligibility and
// status. The publication fence remains the only source of recorded completion.
func observePrivateUpgradeMigrationWithLock(ctx context.Context, root taskdir.RootPin, observed upgradestate.PrivateUpgradeObservation, found bool) (upgradediagnostic.MigrationFacts, error) {
	pending, present, err := migrationjournal.Read(filepath.Join(root.Root(), privatepath.SupervisorDirectory))
	if err != nil {
		// The loader returns the bare binding sentinel for a readable
		// record whose upgrade subjects disagree, and wraps read faults.
		if prooferr.ExactCause(err, protocol.ErrBinding) {
			return upgradediagnostic.MigrationFacts{Fault: upgradediagnostic.TargetUnverified}, err
		}
		return upgradediagnostic.MigrationFacts{Fault: upgradediagnostic.MigrationUnreadable}, err
	}
	if !found {
		// A valid ordinary migration is outside the upgrade fact. The loader
		// rejects an upgrade migration without its matching canonical drain.
		return upgradediagnostic.MigrationFacts{}, nil
	}
	if !present {
		if observed.Phase != upgradestate.UpgradeMigrating {
			return upgradediagnostic.MigrationFacts{Stage: upgradediagnostic.MigrationAbsent}, nil
		}
		if err = requirePrivateUpgradeRecordedCompletion(ctx, root, observed.OperationID); err != nil {
			return upgradediagnostic.MigrationFacts{Fault: upgradediagnostic.CompletionUnverified}, err
		}
		return upgradediagnostic.Complete(true), nil
	}
	if err = validatePrivateUpgradeMigration(ctx, root, pending); err != nil {
		return upgradediagnostic.MigrationFacts{Fault: upgradediagnostic.TargetUnverified}, err
	}
	generation := pending.UpgradeGeneration
	if generation.Completed {
		if err = requirePrivateUpgradePublishedCompletion(root, pending); err != nil {
			return upgradediagnostic.MigrationFacts{Fault: upgradediagnostic.CompletionUnverified}, err
		}
		return upgradediagnostic.Complete(generation.SuccessorPID > 0), nil
	}
	return upgradediagnostic.Pending(pending), nil
}

// Publication may commit history before removing migration and clearing Drain.
// Only the existing Complete owner may perform that final cleanup; this read
// proves the exact published completion without synthesizing Completed=true.
func requirePrivateUpgradeRecordedCompletion(ctx context.Context, root taskdir.RootPin, operation upgradestate.UpgradeOperationID) error {
	base := filepath.Join(root.Root(), privatepath.SupervisorDirectory)
	history, _, err := migrationhistory.Read(base)
	if err != nil {
		return err
	}
	for _, record := range history.Migrations {
		if record.UpgradeGeneration.OperationID != operation {
			continue
		}
		if err := validatePrivateUpgradeMigration(ctx, root, record); err != nil {
			return err
		}
		return requirePrivateUpgradePublishedCompletion(root, record)
	}
	return protocol.ErrBinding
}

func requirePrivateUpgradePublishedCompletion(root taskdir.RootPin, record migration.Record) error {
	base := filepath.Join(root.Root(), privatepath.SupervisorDirectory)
	complete, err := migrationhistory.CompletionRecorded(root.Root(), base, record.UpgradeGeneration.Target, record)
	if err != nil || !complete {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}
