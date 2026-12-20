package waitcustody

import (
	"errors"
	"testing"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
)

func TestPureDaemonWaitCustodyRequiresExactLeaves(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"exact", ErrDaemonWaitCustody, true},
		{"joined exact", errors.Join(ErrDaemonWaitCustody, ErrDaemonWaitCustody), true},
		{"joined fault", errors.Join(ErrDaemonWaitCustody, infraorigin.ErrIdentity), false},
		{"busy", infraprotocol.ErrOwnerBusy, false},
		{"nil", nil, false},
	} {
		if got := Only(test.err); got != test.want {
			t.Errorf("%s: got %t want %t", test.name, got, test.want)
		}
	}
}
