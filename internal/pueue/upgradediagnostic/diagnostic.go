package upgradediagnostic

import "errors"

type MigrationStage string

const (
	MigrationUnknown       MigrationStage = "unknown"
	MigrationAbsent        MigrationStage = "absent"
	TargetPrepared         MigrationStage = "target_prepared"
	SuccessorStartAccepted MigrationStage = "successor_start_accepted"
	CompletionRecorded     MigrationStage = "completion_recorded"
)

type Fault string

const (
	LeaseUnavailable     Fault = "lease_unavailable"
	OperationUnreadable  Fault = "operation_unreadable"
	OperationChanged     Fault = "operation_changed"
	PairUnverified       Fault = "selected_pair_unverified"
	RootUnverified       Fault = "root_unverified"
	MigrationUnreadable  Fault = "migration_unreadable"
	TargetUnverified     Fault = "target_unverified"
	CompletionUnverified Fault = "completion_unverified"
)

type PairState string

const (
	PairUnknown         PairState = "unknown"
	PairUnselected      PairState = "unselected"
	PairPresent         PairState = "recorded_present"
	PairMissingFromDisk PairState = "recorded_missing"
)

type TargetState string

const (
	TargetUnknown   TargetState = "unknown"
	TargetAbsent    TargetState = "absent"
	TargetValidated TargetState = "validated"
)

type BirthState string

const (
	BirthUnknown  BirthState = "unknown"
	BirthNone     BirthState = "none"
	BirthAccepted BirthState = "accepted"
	BirthRecorded BirthState = "birth_recorded"
)

// PredecessorShutdown is a non-monotone snapshot of validated
// pending journal receipts. Acknowledged means clean command completion, not
// closure. Stopped records historical closure, not current process or Wait state.
type PredecessorShutdown struct {
	Requested    bool `json:"requested"`
	Dispatched   bool `json:"dispatched"`
	Acknowledged bool `json:"acknowledged"`
	Stopped      bool `json:"stopped"`
}

// Diagnostic contains only dated-read facts from the exact
// retained operation. Target validation binds records, not executable liveness.
type Diagnostic struct {
	PredecessorShutdown *PredecessorShutdown `json:"predecessor_shutdown,omitempty"`
	Migration           MigrationStage       `json:"migration"`
	Target              TargetState          `json:"target"`
	SelectedPair        PairState            `json:"selected_pair"`
	PredecessorStart    BirthState           `json:"predecessor_start"`
	SuccessorStart      BirthState           `json:"successor_start"`
	Fault               Fault                `json:"fault,omitempty"`
}

func Unknown() Diagnostic {
	return Diagnostic{
		Migration: MigrationUnknown, Target: TargetUnknown,
		SelectedPair: PairUnknown, PredecessorStart: BirthUnknown,
		SuccessorStart: BirthUnknown, Fault: LeaseUnavailable,
	}
}

func InvalidateOnError(diagnostic *Diagnostic, err error) {
	if err != nil {
		diagnostic.PredecessorShutdown = nil
		if diagnostic.Fault == "" {
			diagnostic.Fault = LeaseUnavailable
		}
	}
}

func Project(predecessor BirthState, facts MigrationFacts, err error, pair PairState, pairErr error) (Diagnostic, error) {
	diagnostic := Diagnostic{
		Migration: MigrationUnknown, Target: TargetUnknown,
		SelectedPair:     pair,
		PredecessorStart: predecessor,
		SuccessorStart:   BirthUnknown, Fault: facts.Fault,
	}
	if err != nil {
		return diagnostic, errors.Join(err, pairErr)
	}
	diagnostic.PredecessorShutdown = facts.predecessorShutdown
	diagnostic.Migration = facts.Stage
	diagnostic.Target = TargetValidated
	if facts.Stage == MigrationAbsent {
		diagnostic.Target = TargetAbsent
	}
	accepted := facts.Stage == SuccessorStartAccepted || facts.Stage == CompletionRecorded
	diagnostic.SuccessorStart = Birth(accepted, facts.birth)
	if pairErr != nil {
		diagnostic.PredecessorShutdown = nil
		diagnostic.Fault = PairUnverified
	}
	return diagnostic, pairErr
}

func Birth(accepted, recorded bool) BirthState {
	switch {
	case recorded:
		return BirthRecorded
	case accepted:
		return BirthAccepted
	default:
		return BirthNone
	}
}
