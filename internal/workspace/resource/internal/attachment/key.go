package attachment

import (
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/recordname"
)

const operationRecordPrefix = "operation-"

func Name(operationID string) string {
	return operationRecordPrefix + operationID + ".json"
}

func Parse(name string) (string, bool, error) {
	return recordname.ParseIDName(name, operationRecordPrefix, ".json")
}
