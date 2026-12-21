package reviewtarget

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

// ReviewTarget identifies the repository state a native code review examines.
// Value is empty only for uncommitted changes.
type ReviewTarget struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
}

const (
	ReviewTargetUncommitted = "uncommitted"
	ReviewTargetBase        = "base"
	ReviewTargetCommit      = "commit"
)

// ValidateReviewTarget checks the persisted shape without deciding which
// provider supports it. Provider catalogs apply that capability decision.
func ValidateReviewTarget(target *ReviewTarget) error {
	if target == nil {
		return nil
	}
	switch target.Kind {
	case ReviewTargetUncommitted:
		if target.Value != "" {
			return errors.New("uncommitted review target cannot have a value")
		}
	case ReviewTargetBase, ReviewTargetCommit:
		if !validReviewTargetValue(target.Value) {
			return errors.New("review target value must be a nonblank literal")
		}
	default:
		return fmt.Errorf("unknown review target %q", target.Kind)
	}
	return nil
}

func validReviewTargetValue(value string) bool {
	if !recordtext.Nonblank(value) || len(value) > controlrecord.MaxControlRecordSize || strings.TrimSpace(value) != value || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f || character >= 0x80 && character <= 0x9f {
			return false
		}
	}
	return true
}
