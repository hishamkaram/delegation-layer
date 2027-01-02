package ownerframe

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

type OwnerAction string

const (
	OwnerStatus                  OwnerAction = "status"
	OwnerEnsureOwn               OwnerAction = "ensure-own"
	OwnerEnsureOther             OwnerAction = "ensure-other"
	OwnerRecoverSaved            OwnerAction = "recover-saved"
	OwnerPrepareContinuation     OwnerAction = "prepare-continuation"
	OwnerMigrateOwn              OwnerAction = "migrate-own"
	OwnerRuntimeRestart          OwnerAction = "runtime-restart"
	OwnerRuntimeRestartPreflight OwnerAction = "runtime-restart-preflight"
)

type OwnerReplyCode string

const (
	OwnerOK           OwnerReplyCode = "ok"
	OwnerPending      OwnerReplyCode = "pending"
	OwnerBusy         OwnerReplyCode = "busy"
	OwnerIncompatible OwnerReplyCode = "incompatible"
	OwnerRefused      OwnerReplyCode = "refused"
	OwnerFault        OwnerReplyCode = "fault"
	OwnerTimeout      OwnerReplyCode = "timeout"
	// Another command was still starting the requested other root's owner. An
	// older peer rejects this code with ErrIdentity.
	OwnerStarting OwnerReplyCode = "starting"
)

// Requests name the expected immutable publication, never a new mutable head.
// These values establish shape only; the server authenticates the peer and
// checks the publication, process, target pins and finite deadline against reality.
type OwnerRequest struct {
	Protocol          int                                `json:"protocol"`
	RootID            string                             `json:"root_id"`
	Owner             infrastartup.StartupReference      `json:"owner"`
	PublicationSHA256 string                             `json:"publication_sha256"`
	Client            infrastartup.ProcessIdentity       `json:"client"`
	Action            OwnerAction                        `json:"action"`
	Target            infraorigin.Record                 `json:"target"`
	Context           infralaunch.LaunchContextReference `json:"context"`
	Deadline          string                             `json:"deadline"`
	Source            infrabinding.SavedBindingSource    `json:"source"`
	RestartFrom       infrastartup.StartupReference      `json:"restart_from,omitzero"`
	Initial           infrastartup.InitialOperation      `json:"initial_operation,omitzero"`
	InitialResultFor  infrastartup.StartupReference      `json:"initial_result_for,omitzero"`
}

func (r OwnerRequest) Validate() error {
	if err := validateOwnerSubject(r.Protocol, r.RootID, r.Owner, r.PublicationSHA256); err != nil {
		return err
	}
	if _, err := r.Client.Reference(); err != nil {
		return err
	}
	deadline, err := infraprotocol.CanonicalStartupTime(r.Deadline)
	if err != nil {
		return err
	}
	if deadline.IsZero() {
		return infraorigin.ErrIdentity
	}
	return r.validateOperationSubject()
}

// Every operation has one immutable subject. Zero context means the receiving
// owner's recorded default; other-root birth always names the target context.
// These locators are data. The resident must re-read their canonical owners.
func (r OwnerRequest) validateSelections() error {
	if r.InitialResultFor != (infrastartup.StartupReference{}) && (!OwnPreparationAction(r.Action) || r.InitialResultFor != r.Owner) {
		return infraorigin.ErrIdentity
	}
	if r.Context != (infralaunch.LaunchContextReference{}) {
		if err := r.Context.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (r OwnerRequest) validateOperationSubject() error {
	if err := r.validateSelections(); err != nil {
		return err
	}
	if err := r.rejectForeignSubjects(); err != nil {
		return err
	}
	switch r.Action {
	case OwnerStatus:
		if r.Context != (infralaunch.LaunchContextReference{}) {
			return infraorigin.ErrIdentity
		}
	case OwnerRuntimeRestartPreflight:
		return r.Context.Validate()
	case OwnerEnsureOwn, OwnerMigrateOwn:
	case OwnerRuntimeRestart:
		return r.RestartFrom.Validate()
	case OwnerEnsureOther:
		if r.Initial.Kind == infrastartup.InitialUpgradePreflight {
			return infraorigin.ErrIdentity
		}
		return errors.Join(validateOwnerTarget(r.Target, r.RootID), r.Context.Validate(), r.Initial.Validate(r.Target.RootID))
	case OwnerPrepareContinuation:
		return (infrastartup.InitialOperation{Kind: infrastartup.InitialPrepareContinuation, Source: r.Source}).Validate(r.RootID)
	case OwnerRecoverSaved:
		if r.Source.RootID != r.RootID {
			return infraorigin.ErrIdentity
		}
		return r.Source.Validate()
	default:
		return infraorigin.ErrIdentity
	}
	return nil
}

func (r OwnerRequest) rejectForeignSubjects() error {
	for _, subject := range []struct {
		present bool
		action  OwnerAction
	}{
		{r.Source != (infrabinding.SavedBindingSource{}) && r.Action != OwnerPrepareContinuation, OwnerRecoverSaved},
		{r.Target != (infraorigin.Record{}), OwnerEnsureOther},
		{r.Initial != (infrastartup.InitialOperation{}), OwnerEnsureOther},
		{r.RestartFrom != (infrastartup.StartupReference{}), OwnerRuntimeRestart},
	} {
		if subject.present && r.Action != subject.action {
			return infraorigin.ErrIdentity
		}
	}
	return nil
}

func OwnPreparationAction(action OwnerAction) bool {
	switch action {
	case OwnerEnsureOwn, OwnerRecoverSaved, OwnerPrepareContinuation, OwnerMigrateOwn, OwnerRuntimeRestart:
		return true
	case OwnerStatus, OwnerEnsureOther, OwnerRuntimeRestartPreflight:
		return false
	}
	return false
}

// Replies echo a subject and finite outcome. Their references are not evidence
// of live readiness: callers must compare the requested subject and consult the
// actual publication/startup owner before treating an outcome as operational.
type OwnerReply struct {
	Protocol          int                                    `json:"protocol"`
	RootID            string                                 `json:"root_id"`
	OwnerRef          infrastartup.StartupReference          `json:"owner_ref"`
	PublicationSHA256 string                                 `json:"publication_sha256"`
	Action            OwnerAction                            `json:"action"`
	Target            infraorigin.Record                     `json:"target"`
	Startup           infrastartup.StartupReference          `json:"startup"`
	Code              OwnerReplyCode                         `json:"code"`
	Context           infralaunch.LaunchContextReference     `json:"context"`
	Source            infrabinding.SavedBindingSource        `json:"source"`
	RestartFrom       infrastartup.StartupReference          `json:"restart_from,omitzero"`
	Initial           infrastartup.InitialOperation          `json:"initial_operation,omitzero"`
	InitialResultFor  infrastartup.StartupReference          `json:"initial_result_for,omitzero"`
	Disposition       infradisposition.Disposition           `json:"disposition"`
	Report            infrapreparation.ManualMigrationReport `json:"report,omitzero"`
	RuntimeRestart    infrarestart.RuntimeRestartReport      `json:"runtime_restart,omitzero"`
	Failure           infrapreparation.PreparationFailure    `json:"failure,omitzero"`
	RestartPreflight  infrarestart.RuntimeRestartPreflight   `json:"runtime_restart_preflight,omitzero"`
}

func (r OwnerReply) Validate() error {
	if err := validateOwnerSubject(r.Protocol, r.RootID, r.OwnerRef, r.PublicationSHA256); err != nil {
		return err
	}
	switch r.Code {
	case OwnerStarting:
		return r.validateStarting()
	case OwnerOK, OwnerPending, OwnerBusy, OwnerIncompatible, OwnerRefused, OwnerFault, OwnerTimeout:
	default:
		return infraorigin.ErrIdentity
	}
	if r.Startup != (infrastartup.StartupReference{}) {
		if err := r.Startup.Validate(); err != nil {
			return err
		}
	}
	if err := r.validatePreparationSubject(); err != nil {
		return err
	}
	if err := r.validatePreparationResult(); err != nil {
		return err
	}
	return r.validateActionSubject()
}

func (r OwnerReply) validatePreparationResult() error {
	if err := r.Failure.Validate(); err != nil {
		return err
	}
	if err := r.Report.ValidateCondition(infradisposition.PreparationCondition(r.Code)); err != nil {
		return err
	}
	if r.Action == OwnerMigrateOwn && r.Code == OwnerOK && r.Report == (infrapreparation.ManualMigrationReport{}) {
		return infraorigin.ErrIdentity
	}
	if r.Action != OwnerMigrateOwn && r.Report != (infrapreparation.ManualMigrationReport{}) {
		return infraorigin.ErrIdentity
	}
	if err := r.validateRuntimeRestartResult(); err != nil {
		return err
	}
	if err := r.validateRuntimeRestartPreflight(); err != nil {
		return err
	}
	if (!OwnPreparationAction(r.Action) || r.Code == OwnerOK) && r.Failure != (infrapreparation.PreparationFailure{}) {
		return infraorigin.ErrIdentity
	}
	return nil
}

func (r OwnerReply) validatePreparationSubject() error {
	// Own replies name the canonical own target, while request subjects omit it.
	subjectTarget := r.Target
	if OwnPreparationAction(r.Action) {
		subjectTarget = infraorigin.Record{}
	}
	subject := OwnerRequest{Owner: r.OwnerRef, Action: r.Action, RootID: r.RootID, Target: subjectTarget, Context: r.Context, Source: r.Source, RestartFrom: r.RestartFrom, Initial: r.Initial}
	if OwnPreparationAction(r.Action) {
		subject.InitialResultFor = r.InitialResultFor
	}
	if err := subject.validateOperationSubject(); err != nil {
		return err
	}
	if r.Disposition != (infradisposition.Disposition{}) {
		if r.Action == OwnerStatus || r.Action == OwnerEnsureOther || r.Action == OwnerRuntimeRestartPreflight {
			return infraorigin.ErrIdentity
		}
		return r.Disposition.Validate()
	}
	if r.Code == OwnerOK && OwnPreparationAction(r.Action) && r.RuntimeRestart == (infrarestart.RuntimeRestartReport{}) && (r.Action != OwnerMigrateOwn || r.Report == (infrapreparation.ManualMigrationReport{})) {
		return infraorigin.ErrIdentity
	}
	return nil
}

func (r OwnerReply) validateActionSubject() error {
	accepted := r.Code == OwnerOK || r.Code == OwnerPending
	switch r.Action {
	case OwnerStatus, OwnerRuntimeRestartPreflight:
		if r.Target != (infraorigin.Record{}) || r.Startup != (infrastartup.StartupReference{}) || r.InitialResultFor != (infrastartup.StartupReference{}) {
			return infraorigin.ErrIdentity
		}
	case OwnerEnsureOwn, OwnerRecoverSaved, OwnerPrepareContinuation, OwnerMigrateOwn, OwnerRuntimeRestart:
		return r.validateOwnSubject(accepted)
	case OwnerEnsureOther:
		if r.InitialResultFor != (infrastartup.StartupReference{}) && r.InitialResultFor != r.Startup {
			return infraorigin.ErrIdentity
		}
		if err := validateOwnerTarget(r.Target, r.RootID); err != nil {
			return err
		}
		if accepted {
			return r.Startup.Validate()
		}
	default:
		return infraorigin.ErrIdentity
	}
	return nil
}

func (r OwnerReply) validateOwnSubject(accepted bool) error {
	if r.Target == (infraorigin.Record{}) && !accepted && r.Startup == (infrastartup.StartupReference{}) {
		return nil
	}
	if _, err := infraorigin.NewOrigin(r.Target.Root, r.Target.RootID); err != nil {
		return err
	}
	if r.Target.RootID != r.RootID {
		return infraorigin.ErrIdentity
	}
	if accepted && r.Startup != r.OwnerRef {
		return infraorigin.ErrIdentity
	}
	if r.Startup != (infrastartup.StartupReference{}) && r.Startup != r.OwnerRef {
		return infraorigin.ErrIdentity
	}
	return nil
}

func validateOwnerSubject(protocol int, rootID string, owner infrastartup.StartupReference, publication string) error {
	if protocol != ownerwire.Protocol {
		return errors.Join(infraorigin.ErrIdentity, infraprotocol.ErrOwnerIncompatible)
	}
	return errors.Join(recordid.ValidateRootID(rootID), owner.Validate(), taskdigest.ValidateSHA256(publication))
}

func validateOwnerTarget(target infraorigin.Record, ownerRootID string) error {
	if _, err := infraorigin.NewOrigin(target.Root, target.RootID); err != nil {
		return err
	}
	if target.RootID == ownerRootID {
		return infraorigin.ErrIdentity
	}
	return nil
}

type ownerWireFrame interface {
	OwnerRequest | OwnerReply | OwnerStopRequest | OwnerStopReply | OwnerUpgradeRequest | OwnerUpgradeReply
	Validate() error
}

// ReadOwnerFrame consumes one newline frame. Later frames remain buffered for
// an explicit later read; connection lifetime and I/O deadlines belong to callers.
// Any frame error requires connection closure. Transport faults retain their
// I/O classification; only invalid bytes or domain values claim ErrIdentity.
func ReadOwnerFrame[T ownerWireFrame](input *bufio.Reader) (T, error) {
	data, err := ownerwire.Read(input, infraorigin.ErrIdentity)
	if err != nil {
		var zero T
		return zero, err
	}
	return DecodeOwnerFrame[T](data)
}

func DecodeOwnerFrame[T ownerWireFrame](data []byte) (T, error) {
	var zero T
	var envelope ownerwire.Envelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return zero, ownerwire.Invalid(infraorigin.ErrIdentity, err)
	}
	if !ownerwire.Compatible(envelope) {
		return zero, ownerwire.Invalid(infraorigin.ErrIdentity, infraprotocol.ErrOwnerIncompatible)
	}
	var result T
	if err := controlrecord.DecodeStrict(data, &result); err != nil {
		return zero, ownerwire.Invalid(infraorigin.ErrIdentity, err)
	}
	if err := result.Validate(); err != nil {
		return zero, ownerwire.Invalid(infraorigin.ErrIdentity, err)
	}
	return result, nil
}

func WriteOwnerFrame[T ownerWireFrame](writer io.Writer, frame T) error {
	if err := frame.Validate(); err != nil {
		return ownerwire.Invalid(infraorigin.ErrIdentity, err)
	}
	data, err := controlrecord.MarshalCanonical(frame)
	if err != nil {
		return ownerwire.Invalid(infraorigin.ErrIdentity, err)
	}
	return ownerwire.Write(writer, data, infraorigin.ErrIdentity)
}
