package reviewtarget

import (
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
)

func Apply(a *commandinput.Values) error {
	if a.ReviewTarget == "" {
		return nil
	}
	target, err := parseReviewTarget(a.ReviewTarget)
	if err != nil {
		return err
	}
	a.Config.ReviewTarget = &target
	return nil
}

func parseReviewTarget(value string) (reviewtarget.ReviewTarget, error) {
	if value == reviewtarget.ReviewTargetUncommitted {
		return reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetUncommitted}, nil
	}
	for _, kind := range []string{reviewtarget.ReviewTargetBase, reviewtarget.ReviewTargetCommit} {
		prefix := kind + ":"
		if strings.HasPrefix(value, prefix) {
			target := reviewtarget.ReviewTarget{Kind: kind, Value: strings.TrimPrefix(value, prefix)}
			if err := reviewtarget.ValidateReviewTarget(&target); err != nil {
				return reviewtarget.ReviewTarget{}, err
			}
			return target, nil
		}
	}
	return reviewtarget.ReviewTarget{}, errors.New("review target must be uncommitted, base:BRANCH, or commit:SHA")
}
