package scheduleid

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Validate(id string) error {
	if err := recordid.ValidateTaskID(id); err != nil {
		return fmt.Errorf("schedule id: %w", err)
	}
	return nil
}
