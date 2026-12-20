package ownercontact_test

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownercontact"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/retainedfault"

	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

func TestInfrastructureRoutingTypedContactCannotHideAnotherCause(t *testing.T) {
	ref := infrastartup.StartupReference{Sequence: 1, Epoch: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64)}
	contact := &infrastructure.OwnerContactRequiredError{Startup: ref}
	other := ref
	other.Sequence++
	for _, fixture := range []struct {
		name  string
		err   error
		clean bool
	}{
		{"typed", contact, true},
		{"wrapped", fmt.Errorf("owner selection: %w", contact), true},
		{"same reference", errors.Join(contact, contact), true},
		{"different reference", errors.Join(contact, &infrastructure.OwnerContactRequiredError{Startup: other}), false},
		{"independent cause", errors.Join(contact, os.ErrPermission), false},
		{"retained owner", &retainedfault.Error{Cause: contact}, false},
		{"invalid reference", &infrastructure.OwnerContactRequiredError{}, false},
		{"nil", nil, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			selected, clean := ownercontact.Recognize(fixture.err)
			if clean != fixture.clean || clean && selected != ref {
				t.Fatalf("unsafe contact fallthrough: clean=%t reference=%+v", clean, selected)
			}
		})
	}
}
