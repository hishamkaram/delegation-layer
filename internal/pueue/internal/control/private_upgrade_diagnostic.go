package control

import (
	"context"
	"errors"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type PrivateUpgradeMigrationStage string

const (
	PrivateUpgradeMigrationUnknown                PrivateUpgradeMigrationStage = "unknown"
	PrivateUpgradeMigrationAbsent                 PrivateUpgradeMigrationStage = "absent"
	PrivateUpgradeMigrationTargetPrepared         PrivateUpgradeMigrationStage = "target_prepared"
	PrivateUpgradeMigrationSuccessorStartAccepted PrivateUpgradeMigrationStage = "successor_start_accepted"
	PrivateUpgradeMigrationCompletionRecorded     PrivateUpgradeMigrationStage = "completion_recorded"
)

type PrivateUpgradeDiagnosticFault string

const (
	PrivateUpgradeLeaseUnavailable     PrivateUpgradeDiagnosticFault = "lease_unavailable"
	PrivateUpgradeOperationUnreadable  PrivateUpgradeDiagnosticFault = "operation_unreadable"
	PrivateUpgradeOperationChanged     PrivateUpgradeDiagnosticFault = "operation_changed"
	PrivateUpgradePairUnverified       PrivateUpgradeDiagnosticFault = "selected_pair_unverified"
	PrivateUpgradeRootUnverified       PrivateUpgradeDiagnosticFault = "root_unverified"
	PrivateUpgradeMigrationUnreadable  PrivateUpgradeDiagnosticFault = "migration_unreadable"
	PrivateUpgradeTargetUnverified     PrivateUpgradeDiagnosticFault = "target_unverified"
	PrivateUpgradeCompletionUnverified PrivateUpgradeDiagnosticFault = "completion_unverified"
)

type PrivateUpgradePairState string

const (
	privateUpgradePairUnknown         PrivateUpgradePairState = "unknown"
	privateUpgradePairUnselected      PrivateUpgradePairState = "unselected"
	privateUpgradePairPresent         PrivateUpgradePairState = "recorded_present"
	privateUpgradePairMissingFromDisk PrivateUpgradePairState = "recorded_missing"
)

type PrivateUpgradeTargetState string

const (
	privateUpgradeTargetUnknown   PrivateUpgradeTargetState = "unknown"
	privateUpgradeTargetAbsent    PrivateUpgradeTargetState = "absent"
	privateUpgradeTargetValidated PrivateUpgradeTargetState = "validated"
)

type PrivateUpgradeBirthState string

const (
	privateUpgradeBirthUnknown  PrivateUpgradeBirthState = "unknown"
	privateUpgradeBirthNone     PrivateUpgradeBirthState = "none"
	privateUpgradeBirthAccepted PrivateUpgradeBirthState = "accepted"
	privateUpgradeBirthRecorded PrivateUpgradeBirthState = "birth_recorded"
)

// PrivateUpgradePredecessorShutdown is a non-monotone snapshot of validated
// pending journal receipts. Acknowledged means clean command completion, not
// closure. Stopped records historical closure, not current process or Wait state.
type PrivateUpgradePredecessorShutdown struct {
	Requested    bool `json:"requested"`
	Dispatched   bool `json:"dispatched"`
	Acknowledged bool `json:"acknowledged"`
	Stopped      bool `json:"stopped"`
}

// PrivateUpgradeDiagnostic contains only dated-read facts from the exact
// retained operation. Target validation binds records, not executable liveness.
type PrivateUpgradeDiagnostic struct {
	PredecessorShutdown *PrivateUpgradePredecessorShutdown `json:"predecessor_shutdown,omitempty"`
	Migration           PrivateUpgradeMigrationStage       `json:"migration"`
	Target              PrivateUpgradeTargetState          `json:"target"`
	SelectedPair        PrivateUpgradePairState            `json:"selected_pair"`
	PredecessorStart    PrivateUpgradeBirthState           `json:"predecessor_start"`
	SuccessorStart      PrivateUpgradeBirthState           `json:"successor_start"`
	Fault               PrivateUpgradeDiagnosticFault      `json:"fault,omitempty"`
}

// ReadPrivateUpgradeDiagnostic uses the existing bootstrap lock without
// creating it. A changed operation or root invalidates the whole observation.
func ReadPrivateUpgradeDiagnostic(ctx context.Context, root taskdir.RootPin, expected PrivateUpgradeObservation) (diagnostic PrivateUpgradeDiagnostic, resultErr error) {
	diagnostic = unknownPrivateUpgradeDiagnostic()
	resultErr = WithExistingBootstrapLockContext(ctx, root.Root(), func(locked context.Context) error {
		var err error
		_, diagnostic, err = readPrivateUpgradeDiagnosticSubjectWithLock(locked, root, expected)
		return err
	})
	invalidateUpgradeDiagnosticOnError(&diagnostic, resultErr)
	return diagnostic, resultErr
}

func unknownPrivateUpgradeDiagnostic() PrivateUpgradeDiagnostic {
	return PrivateUpgradeDiagnostic{
		Migration: PrivateUpgradeMigrationUnknown, Target: privateUpgradeTargetUnknown,
		SelectedPair: privateUpgradePairUnknown, PredecessorStart: privateUpgradeBirthUnknown,
		SuccessorStart: privateUpgradeBirthUnknown, Fault: PrivateUpgradeLeaseUnavailable,
	}
}

func invalidateUpgradeDiagnosticOnError(diagnostic *PrivateUpgradeDiagnostic, err error) {
	if err != nil {
		diagnostic.PredecessorShutdown = nil
		if diagnostic.Fault == "" {
			diagnostic.Fault = PrivateUpgradeLeaseUnavailable
		}
	}
}

// ReadPrivateUpgradeDiagnosticWithLock shares the ordinary diagnostic's exact
// canonical read. The caller must retain the existing bootstrap EX throughout.
func ReadPrivateUpgradeDiagnosticWithLock(ctx context.Context, root taskdir.RootPin, expected PrivateUpgradeObservation) (diagnostic PrivateUpgradeDiagnostic, resultErr error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return unknownPrivateUpgradeDiagnostic(), err
	}
	_, diagnostic, resultErr = readPrivateUpgradeDiagnosticSubjectWithLock(ctx, root, expected)
	return diagnostic, resultErr
}

// PrivateUpgradePredecessorSubject is internal observation metadata. Pair paths
// are the retained selection, never a new executable lookup or public output.
type PrivateUpgradePredecessorSubject struct {
	Observation      PrivateUpgradeObservation `json:"-"`
	Diagnostic       PrivateUpgradeDiagnostic  `json:"-"`
	ClientExecutable string                    `json:"-"`
	DaemonExecutable string                    `json:"-"`
}

// Equal compares values rather than the addresses of optional receipt snapshots.
func (subject PrivateUpgradePredecessorSubject) Equal(other PrivateUpgradePredecessorSubject) bool {
	left, right := subject.Diagnostic, other.Diagnostic
	if (left.PredecessorShutdown == nil) != (right.PredecessorShutdown == nil) {
		return false
	}
	if left.PredecessorShutdown != nil && *left.PredecessorShutdown != *right.PredecessorShutdown {
		return false
	}
	left.PredecessorShutdown, right.PredecessorShutdown = nil, nil
	return subject.Observation == other.Observation && subject.ClientExecutable == other.ClientExecutable && subject.DaemonExecutable == other.DaemonExecutable && left == right
}

func ReadPrivateUpgradePredecessorSubjectWithLock(ctx context.Context, root taskdir.RootPin, expected PrivateUpgradeObservation) (PrivateUpgradePredecessorSubject, error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return PrivateUpgradePredecessorSubject{Diagnostic: unknownPrivateUpgradeDiagnostic()}, err
	}
	drain, diagnostic, err := readPrivateUpgradeDiagnosticSubjectWithLock(ctx, root, expected)
	if err != nil {
		return PrivateUpgradePredecessorSubject{Diagnostic: diagnostic}, err
	}
	return PrivateUpgradePredecessorSubject{Observation: drain.observation(), Diagnostic: diagnostic, ClientExecutable: drain.SelectedPair.ClientExecutable, DaemonExecutable: drain.SelectedPair.DaemonExecutable}, nil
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
func ObservePrivateUpgradePredecessorTransportWithLock(ctx context.Context, root taskdir.RootPin, subject PrivateUpgradePredecessorSubject, options Options) (*Client, PrivateUpgradePredecessorTransportObservation, error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return nil, PrivateUpgradePredecessorTransportObservation{}, err
	}
	probeContext, cancel, options, err := privateProbeOptions(ctx, options)
	if err != nil {
		return nil, PrivateUpgradePredecessorTransportObservation{}, err
	}
	defer cancel()
	if err = checkPrivateUpgradeRoot(probeContext, root); err != nil {
		return nil, PrivateUpgradePredecessorTransportObservation{}, err
	}
	client, err := bindRecordedPredecessorTransport(probeContext, root.Root(), subject.Observation.Predecessor, options)
	if err != nil {
		return nil, PrivateUpgradePredecessorTransportObservation{}, err
	}
	source, err := observedPredecessorTransportSource(root.Root(), client)
	if client.Binding() != subject.Observation.Predecessor {
		err = errors.Join(err, ErrBinding)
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
		if endpointObserved && source != "" && task.AllErrorCauses(err, func(leaf error) bool { return matchesExactUpgradeCause(leaf, ErrBinding) }) {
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
	case privateRecoveryConfigPath(root):
		return PrivateUpgradePredecessorValidatedAlias, nil
	default:
		return "", ErrBinding
	}
}

func readPrivateUpgradeDiagnosticSubjectWithLock(ctx context.Context, root taskdir.RootPin, expected PrivateUpgradeObservation) (drain privateUpgradeDrain, diagnostic PrivateUpgradeDiagnostic, resultErr error) {
	diagnostic = unknownPrivateUpgradeDiagnostic()
	defer func() { invalidateUpgradeDiagnosticOnError(&diagnostic, resultErr) }()
	if err := checkPrivateUpgradeRoot(ctx, root); err != nil {
		diagnostic.Fault = PrivateUpgradeRootUnverified
		return drain, diagnostic, err
	}
	var found bool
	var err error
	drain, found, err = readPrivateUpgrade(root, expected.OperationID)
	if errors.Is(err, ErrPrivateUpgradeOperation) || err == nil && (!found || drain.observation() != expected) {
		diagnostic.Fault = PrivateUpgradeOperationChanged
		return drain, diagnostic, ErrPrivateUpgradeOperation
	}
	if err != nil {
		diagnostic.Fault = PrivateUpgradeOperationUnreadable
		return drain, diagnostic, err
	}
	observed, observeErr := readUpgradeDiagnosticWithLock(ctx, root, drain)
	if err = checkPrivateUpgradeRoot(ctx, root); err != nil {
		diagnostic.Fault = PrivateUpgradeRootUnverified
		return drain, diagnostic, errors.Join(observeErr, err)
	}
	return drain, observed, observeErr
}

func readUpgradeDiagnosticWithLock(ctx context.Context, root taskdir.RootPin, drain privateUpgradeDrain) (PrivateUpgradeDiagnostic, error) {
	migration, err := observePrivateUpgradeMigrationWithLock(ctx, root, drain.observation(), true)
	pair, pairErr := observeUpgradeDiagnosticPair(drain.SelectedPair)
	diagnostic := PrivateUpgradeDiagnostic{
		Migration: PrivateUpgradeMigrationUnknown, Target: privateUpgradeTargetUnknown,
		SelectedPair:     pair,
		PredecessorStart: upgradeDiagnosticBirth(drain.PredecessorStart.accepted(), drain.PredecessorStart.PID > 0),
		SuccessorStart:   privateUpgradeBirthUnknown, Fault: migration.fault,
	}
	if err != nil {
		return diagnostic, errors.Join(err, pairErr)
	}
	diagnostic.PredecessorShutdown = migration.predecessorShutdown
	diagnostic.Migration = migration.stage
	diagnostic.Target = privateUpgradeTargetValidated
	if migration.stage == PrivateUpgradeMigrationAbsent {
		diagnostic.Target = privateUpgradeTargetAbsent
	}
	accepted := migration.stage == PrivateUpgradeMigrationSuccessorStartAccepted || migration.stage == PrivateUpgradeMigrationCompletionRecorded
	diagnostic.SuccessorStart = upgradeDiagnosticBirth(accepted, migration.birth)
	if pairErr != nil {
		diagnostic.PredecessorShutdown = nil
		diagnostic.Fault = PrivateUpgradePairUnverified
	}
	return diagnostic, pairErr
}

func observeUpgradeDiagnosticPair(pair privateUpgradePair) (PrivateUpgradePairState, error) {
	if pair == (privateUpgradePair{}) {
		return privateUpgradePairUnselected, nil
	}
	missing, err := privateUpgradePairMissing(pair)
	switch {
	case err != nil:
		return privateUpgradePairUnknown, err
	case missing:
		return privateUpgradePairMissingFromDisk, nil
	default:
		return privateUpgradePairPresent, nil
	}
}

func upgradeDiagnosticBirth(accepted, recorded bool) PrivateUpgradeBirthState {
	switch {
	case recorded:
		return privateUpgradeBirthRecorded
	case accepted:
		return privateUpgradeBirthAccepted
	default:
		return privateUpgradeBirthNone
	}
}

// The canonical classification needs sentinel identity. A custom Is method
// or a wrapped marker can also carry an independent fault.
func matchesExactUpgradeCause(cause, expected error) bool {
	value := reflect.ValueOf(cause)
	return value.IsValid() && value.Comparable() && value.Equal(reflect.ValueOf(expected))
}
