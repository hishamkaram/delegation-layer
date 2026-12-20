package origin

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// GatewayOrigin is immutable request correlation, never task lifecycle authority.
type GatewayOrigin struct {
	GatewayID            string `json:"gateway_id"`
	AdmissionGeneration  string `json:"admission_generation"`
	OperationID          string `json:"operation_id"`
	PrincipalRef         string `json:"principal_ref"`
	GatewayRequestSHA256 string `json:"gateway_request_sha256"`
	Binding              string `json:"binding,omitempty"`
}

var opaqueConnectorID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func ValidateConnectorID(id string) error {
	if !opaqueConnectorID.MatchString(id) {
		return errors.New("connector ID must contain 1..128 ASCII letters, digits, dot, underscore, colon or hyphen")
	}
	return nil
}

func ValidateGatewayOrigin(origin GatewayOrigin) error {
	for _, id := range []string{origin.GatewayID, origin.AdmissionGeneration, origin.OperationID, origin.PrincipalRef} {
		if err := ValidateConnectorID(id); err != nil {
			return err
		}
	}
	if len(origin.Binding) > controlrecord.MaxControlRecordSize || !utf8.ValidString(origin.Binding) || strings.ContainsRune(origin.Binding, '\x00') {
		return fmt.Errorf("%w: invalid origin binding", recordfault.ErrIdentityMismatch)
	}
	return taskdigest.ValidateSHA256(origin.GatewayRequestSHA256)
}

func (origin *GatewayOrigin) Clone() *GatewayOrigin {
	if origin == nil {
		return nil
	}
	copy := *origin
	return &copy
}
