package recordtime

import (
	"fmt"
	"time"
)

func Validate(value string) error {
	if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
		return fmt.Errorf("invalid required RFC3339 timestamp: %w", err)
	}
	return nil
}
