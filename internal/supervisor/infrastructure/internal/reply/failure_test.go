package reply

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestQuietFailureCodeNamesAStartOnlyForAnotherRoot(t *testing.T) {
	contention := startcontention.InProgress(task.ErrLockBusy)
	for _, test := range []struct {
		name   string
		action ownerframe.OwnerAction
		err    error
		code   ownerframe.OwnerReplyCode
		quiet  bool
	}{
		{"another root starts", ownerframe.OwnerEnsureOther, contention, ownerframe.OwnerStarting, true},
		{"another root busy", ownerframe.OwnerEnsureOther, task.ErrLockBusy, ownerframe.OwnerBusy, true},
		{"own root", ownerframe.OwnerEnsureOwn, contention, ownerframe.OwnerBusy, true},
		{"beside a fault", ownerframe.OwnerEnsureOther, errors.Join(contention, errors.New("close failed")), ownerframe.OwnerFault, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := ownerframe.ReplyFor(wirefixture.PreparationSubject(test.action), ownerframe.OwnerFault)
			if code, quiet := QuietFailureCode(reply, test.err, infrapreparation.PreparationFailure{}); code != test.code || quiet != test.quiet {
				t.Fatalf("code=%s quiet=%t", code, quiet)
			}
		})
	}
}
