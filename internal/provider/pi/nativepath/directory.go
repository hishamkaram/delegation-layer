package nativepath

import (
	"errors"
	"fmt"
	"os"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
)

func ValidateExistingDirectory(path, label string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: inspect %s: %w", picontract.ErrUnsupportedProfile, label, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", picontract.ErrUnsupportedProfile, label)
	}
	return nil
}
