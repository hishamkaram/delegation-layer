package cachepath

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func Name(family string, sequence uint64) (string, error) {
	if sequence == 0 || len(family) == 0 || len(family) > 24 {
		return "", task.ErrEvidenceFault
	}
	for index, c := range family {
		if c < 'a' || c > 'z' {
			if index == 0 || c < '0' || c > '9' {
				return "", task.ErrEvidenceFault
			}
		}
	}
	return fmt.Sprintf("%s-%020d.json", family, sequence), nil
}
