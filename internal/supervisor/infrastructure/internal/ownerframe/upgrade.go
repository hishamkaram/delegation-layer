package ownerframe

import (
	"errors"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

// V5 has distinct DTOs. Strict decoding forbids every legacy operation subject,
// including initial_result_for, even when its supplied value would be zero.
type OwnerUpgradeRequest struct {
	Protocol          int                           `json:"protocol"`
	RootID            string                        `json:"root_id"`
	Owner             infrastartup.StartupReference `json:"owner"`
	PublicationSHA256 string                        `json:"publication_sha256"`
	Client            infrastartup.ProcessIdentity  `json:"client"`
	Deadline          string                        `json:"deadline"`
	Request           infraupgrade.UpgradeRequest   `json:"request"`
}

type OwnerUpgradeReply struct {
	Protocol          int                           `json:"protocol"`
	RootID            string                        `json:"root_id"`
	Owner             infrastartup.StartupReference `json:"owner"`
	PublicationSHA256 string                        `json:"publication_sha256"`
	Client            infrastartup.ProcessIdentity  `json:"client"`
	Deadline          string                        `json:"deadline"`
	Request           infraupgrade.UpgradeRequest   `json:"request"`
	Outcome           infraupgrade.UpgradeOutcome   `json:"outcome"`
}

func (r OwnerUpgradeRequest) Validate() error {
	if r.Protocol != ownerwire.UpgradeProtocol {
		return infraprotocol.ErrOwnerIncompatible
	}
	return errors.Join(r.Request.Validate(), r.AuthenticationRequest().Validate())
}

// The projection reuses native/record authentication only, exactly as stop1
// does. V5 action, OP and context are independently validated at both edges.
func (r OwnerUpgradeRequest) AuthenticationRequest() OwnerRequest {
	return OwnerRequest{
		Protocol: ownerwire.Protocol, RootID: r.RootID, Owner: r.Owner,
		PublicationSHA256: r.PublicationSHA256, Client: r.Client, Deadline: r.Deadline, Action: OwnerStatus,
	}
}

func (r OwnerUpgradeReply) Subject() OwnerUpgradeRequest {
	return OwnerUpgradeRequest{
		Protocol: r.Protocol, RootID: r.RootID, Owner: r.Owner,
		PublicationSHA256: r.PublicationSHA256, Client: r.Client, Deadline: r.Deadline, Request: r.Request,
	}
}

func (r OwnerUpgradeReply) Validate() error {
	if err := errors.Join(r.Subject().Validate(), infraupgrade.ValidateUpgradeOutcomeSubject(r.Request, r.Outcome)); err != nil {
		return err
	}
	if r.Outcome == (infraupgrade.UpgradeOutcome{}) {
		return infraorigin.ErrIdentity
	}
	if r.Request.Action == infraupgrade.UpgradeStatus && (r.Outcome.Report != (infraupgrade.UpgradeReport{}) || r.Outcome.Disposition != (infradisposition.Disposition{}) || r.Outcome.FailureFact != (infraupgrade.UpgradeFailureFact{})) {
		return infraorigin.ErrIdentity
	}
	return nil
}

func UpgradeReply(request OwnerUpgradeRequest, outcome infraupgrade.UpgradeOutcome) OwnerUpgradeReply {
	return OwnerUpgradeReply{
		Protocol: request.Protocol, RootID: request.RootID, Owner: request.Owner,
		PublicationSHA256: request.PublicationSHA256, Client: request.Client, Deadline: request.Deadline,
		Request: request.Request, Outcome: outcome,
	}
}
