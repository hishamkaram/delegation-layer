package retained

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Join(ctx context.Context, cause error) (pending, completed bool, resultErr error) {
	if ctx == nil {
		return true, false, fmt.Errorf("%w: resident cleanup requires a context", infraorigin.ErrIdentity)
	}
	owners, invalid := Completions(cause)
	resultErr, pending = invalid, invalid != nil
	completed = invalid == nil
	for _, owner := range owners {
		done := owner.CleanupDone()
		if done == nil {
			resultErr = errors.Join(resultErr, invalidResidentCleanup())
			pending = true
			completed = false
			continue
		}
		if !awaitResidentCleanup(ctx, done) {
			resultErr = errors.Join(resultErr, ctx.Err())
			pending = true
			completed = false
			continue
		}
		resultErr = errors.Join(resultErr, owner.CleanupErr())
		pending = pending || owner.CleanupPending()
	}
	return pending, completed, resultErr
}

func Completions(cause error) ([]ResidentCleanupCompletion, error) {
	var owners []ResidentCleanupCompletion
	var invalid error
	seen := make(map[ResidentCleanupCompletion]struct{})
	prooferr.AnyErrorNode(cause, func(node error) bool {
		var marker interface{ RetainsResidentCleanup() }
		if !errors.As(node, &marker) {
			return false
		}
		var owner ResidentCleanupCompletion
		if _, direct := node.(interface{ RetainsResidentCleanup() }); direct {
			if !errors.As(node, &owner) || !sameResidentCleanupNode(node, owner) {
				invalid = errors.Join(invalid, invalidResidentCleanup())
				return false
			}
		} else if !errors.As(node, &owner) {
			invalid = errors.Join(invalid, invalidResidentCleanup())
			return false
		}
		value := reflect.ValueOf(owner)
		if !value.IsValid() || !value.Comparable() || value.Kind() == reflect.Pointer && value.IsNil() {
			invalid = errors.Join(invalid, invalidResidentCleanup())
			return false
		}
		if _, duplicate := seen[owner]; !duplicate {
			seen[owner] = struct{}{}
			owners = append(owners, owner)
		}
		return false
	})
	return owners, invalid
}

// A direct marker must implement the full port itself. A nested completion
// cannot account for the outer node's unknown resources. Comparable error nodes
// use the same identity semantics as the collection's map keys.
func sameResidentCleanupNode(node error, owner ResidentCleanupCompletion) bool {
	left, right := reflect.ValueOf(node), reflect.ValueOf(owner)
	return left.IsValid() && right.IsValid() && left.Comparable() && right.Comparable() && left.Equal(right)
}

func invalidResidentCleanup() error {
	return fmt.Errorf("%w: retained resident cleanup has no valid completion owner", infraorigin.ErrIdentity)
}

func awaitResidentCleanup(ctx context.Context, done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
}
