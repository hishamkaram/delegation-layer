package schedulebrief

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/config"
	schedulecommand "github.com/hishamkaram/delegation-layer/internal/scheduler/command"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Read(path string, readBrief func(string) ([]byte, error)) ([]byte, error) {
	briefPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	length, err := config.ValidateBriefFile(briefPath)
	if err != nil {
		return nil, Classify(err)
	}
	if length == 0 {
		return nil, schedulecommand.InvalidInput(config.ErrBriefEmpty)
	}
	brief, err := readBrief(briefPath)
	return brief, Classify(err)
}

func Classify(err error) error {
	var unreachable *config.UnreachableError
	if invalidInput(err) || errors.As(err, &unreachable) && prooferr.Explains(unreachable, err) {
		return schedulecommand.InvalidInput(err)
	}
	return err
}

// invalidInput excludes joined operational faults from invalid-input guidance.
func invalidInput(err error) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !invalidInput(cause) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return invalidInput(wrapped.Unwrap())
	}
	return errors.Is(err, config.ErrBriefNotFound) || errors.Is(err, config.ErrBriefNotRegular) || errors.Is(err, config.ErrBriefTooLarge) || errors.Is(err, config.ErrBriefEmpty) || errors.Is(err, controlrecord.ErrControlRecordTooBig)
}
