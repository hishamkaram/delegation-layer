package launchargument

import (
	"fmt"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func Bind(args []string, index int, path string) error {
	if index < 0 || index >= len(args) || args[index] != "" {
		return fmt.Errorf("%w: invalid reserved launch argument", taskfault.ErrIdentityMismatch)
	}
	args[index] = path
	return nil
}
