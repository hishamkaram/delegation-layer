package inspectionproof

import (
	"encoding/json"
)

type inspectionAdmissionDecision uint8

const (
	inspectionAdmissionPending inspectionAdmissionDecision = iota
	inspectionAdmissionEligible
	inspectionAdmissionUnavailable
)

type inspectionAdmissionEvaluation struct {
	decision inspectionAdmissionDecision
	facts    json.RawMessage
	recorded bool
}
