package evidencefixture

import (
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func lenOrZero(value *[]byte) int {
	if value == nil {
		return 0
	}
	return len(*value)
}

func digestOrNil(value *[]byte) string {
	if value == nil {
		return taskdigest.ComputeSHA256(nil)
	}
	return taskdigest.ComputeSHA256(*value)
}
