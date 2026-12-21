package inspectionfixture

import (
	"encoding/json"

	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func Definition() *providerinspection.InspectionDefinition {
	return &providerinspection.InspectionDefinition{
		Revision: "native-metadata-v1", Executable: "/usr/bin/security", ExecutableSHA256: taskdigest.ComputeSHA256([]byte("helper")),
		Arguments: []string{"fixed-argument"}, Directory: "/workspace", Environment: []string{"LANG=C"}, OutputLimit: providerinspection.MaxInspectionOutput,
		Project: func([]byte) (json.RawMessage, error) { return json.RawMessage(`{"eligible":true}`), nil },
	}
}
