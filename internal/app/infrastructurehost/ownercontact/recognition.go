package ownercontact

import (
	"errors"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/cleanupclaim"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Recognize(err error) (infrastartup.StartupReference, bool) {
	if cleanupclaim.Retained(err) {
		return infrastartup.StartupReference{}, false
	}
	var contact *infrastructure.OwnerContactRequiredError
	if !errors.As(err, &contact) || contact == nil || contact.Startup.Validate() != nil {
		return infrastartup.StartupReference{}, false
	}
	clean := prooferr.AllErrorCauses(err, func(cause error) bool {
		var current *infrastructure.OwnerContactRequiredError
		// A virtual As projection cannot certify that this leaf is a clean contact refusal.
		return errors.As(cause, &current) && current != nil &&
			reflect.TypeOf(cause) == reflect.TypeOf(current) && current.Startup == contact.Startup
	})
	return contact.Startup, clean
}
