package exchangefixture

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
)

func RequireContactError(t *testing.T, err error) {
	t.Helper()
	var contactErr exchange.Error
	if !errors.As(err, &contactErr) || err.Error() != "infrastructure owner contact failed" {
		t.Fatalf("contact error was not redacted: %v", err)
	}
}
