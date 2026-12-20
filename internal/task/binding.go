package task

import (
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// ValidateBoundRecord checks the schema and identity shared by task evidence.
func ValidateBoundRecord(schema int, root, id, spec, meta string) error {
	if schema != SchemaVersion {
		return taskfault.ErrUnsupportedSchema
	}
	for _, err := range []error{recordid.ValidateRootID(root), recordid.ValidateTaskID(id), taskdigest.ValidateSHA256(spec), taskdigest.ValidateSHA256(meta)} {
		if err != nil {
			return err
		}
	}
	return nil
}
