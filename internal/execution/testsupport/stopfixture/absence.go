package stopfixture

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
)

func NoExpiry(t *testing.T) expiry.Stopper {
	t.Helper()
	return Prepare(func(time.Time) (expiry.BudgetRequest, error) {
		t.Error("cancellation or early completion invented budget expiry")
		return nil, errors.New("unexpected budget expiry")
	})
}
