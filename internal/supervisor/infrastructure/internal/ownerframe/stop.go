package ownerframe

import (
	"bufio"
	"encoding/json"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

type OwnerStopRequest struct {
	StopProtocol      int                           `json:"stop_protocol"`
	RootID            string                        `json:"root_id"`
	Owner             infrastartup.StartupReference `json:"owner"`
	PublicationSHA256 string                        `json:"publication_sha256"`
	Client            infrastartup.ProcessIdentity  `json:"client"`
	Deadline          string                        `json:"deadline"`
}

type OwnerStopCode string

const (
	OwnerStopAccepted OwnerStopCode = "accepted"
	OwnerStopBusy     OwnerStopCode = "busy"
	OwnerStopFault    OwnerStopCode = "fault"
)

type OwnerStopReply struct {
	StopProtocol      int                           `json:"stop_protocol"`
	RootID            string                        `json:"root_id"`
	Owner             infrastartup.StartupReference `json:"owner"`
	PublicationSHA256 string                        `json:"publication_sha256"`
	Code              OwnerStopCode                 `json:"code"`
}

func validateStopSubject(protocol int, rootID string, owner infrastartup.StartupReference, publication string) error {
	if protocol != ownerwire.StopProtocol {
		return infraprotocol.ErrOwnerIncompatible
	}
	return errors.Join(recordid.ValidateRootID(rootID), owner.Validate(), taskdigest.ValidateSHA256(publication))
}

func (r OwnerStopRequest) Validate() error {
	if err := validateStopSubject(r.StopProtocol, r.RootID, r.Owner, r.PublicationSHA256); err != nil {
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
	return nil
}

func (r OwnerStopReply) Validate() error {
	if err := validateStopSubject(r.StopProtocol, r.RootID, r.Owner, r.PublicationSHA256); err != nil {
		return err
	}
	switch r.Code {
	case OwnerStopAccepted, OwnerStopBusy, OwnerStopFault:
		return nil
	default:
		return infraorigin.ErrIdentity
	}
}

// Authentication consumes the existing local status subject. This conversion
// is server-local; no preparation data or protocol is accepted from stop wire.
func (r OwnerStopRequest) AuthenticationRequest() OwnerRequest {
	return OwnerRequest{Protocol: ownerwire.Protocol, RootID: r.RootID, Owner: r.Owner, PublicationSHA256: r.PublicationSHA256, Client: r.Client, Deadline: r.Deadline, Action: OwnerStatus}
}

func ReadOwnerControlFrame(input *bufio.Reader) (OwnerRequest, OwnerStopRequest, OwnerUpgradeRequest, error) {
	data, err := ownerwire.Read(input, infraorigin.ErrIdentity)
	if err != nil {
		return OwnerRequest{}, OwnerStopRequest{}, OwnerUpgradeRequest{}, err
	}
	var selector ownerwire.Envelope
	if err = json.Unmarshal(data, &selector); err != nil {
		return OwnerRequest{}, OwnerStopRequest{}, OwnerUpgradeRequest{}, ownerwire.Invalid(infraorigin.ErrIdentity, err)
	}
	if selector.StopProtocol != 0 {
		stop, decodeErr := DecodeOwnerFrame[OwnerStopRequest](data)
		return OwnerRequest{}, stop, OwnerUpgradeRequest{}, decodeErr
	}
	if selector.Protocol == ownerwire.UpgradeProtocol {
		upgrade, decodeErr := DecodeOwnerFrame[OwnerUpgradeRequest](data)
		return OwnerRequest{}, OwnerStopRequest{}, upgrade, decodeErr
	}
	request, err := DecodeOwnerFrame[OwnerRequest](data)
	return request, OwnerStopRequest{}, OwnerUpgradeRequest{}, err
}
