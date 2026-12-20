package queuelabel

import (
	"strings"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Parse(rootID, label, taskPrefix string) (taskID string, inspectionWorker, matched bool) {
	if strings.HasPrefix(label, taskPrefix) {
		return strings.TrimPrefix(label, taskPrefix), false, true
	}
	inspectionPrefix := (queueprotocol.InspectionIdentity{RootID: rootID}).Group() + "-"
	if strings.HasPrefix(label, inspectionPrefix) {
		return strings.TrimPrefix(label, inspectionPrefix), true, true
	}
	return "", false, false
}
