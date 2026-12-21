package recordcodec

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func ValidateName(name string) error {
	if !strings.HasSuffix(name, ".json") || len(name) > 64 {
		return fmt.Errorf("%w: invalid control record name", task.ErrEvidenceFault)
	}
	stem := strings.TrimSuffix(name, ".json")
	if stem == "" {
		return fmt.Errorf("%w: invalid control record name", task.ErrEvidenceFault)
	}
	for _, char := range stem {
		if char != '-' && (char < '0' || char > '9') && (char < 'a' || char > 'z') {
			return fmt.Errorf("%w: invalid control record name", task.ErrEvidenceFault)
		}
	}
	return nil
}

func EncodePut(name string, record any) ([]byte, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	return MarshalControl(record)
}
