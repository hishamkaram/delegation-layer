package setup

import (
	"time"
)

// UnlimitedStartupTimeout bounds preparation when execution has no deadline.
const UnlimitedStartupTimeout = 30 * time.Second

func StartupDeadline(options Options) time.Time {
	if options.Unlimited && options.StartupDeadline.IsZero() {
		return options.Now().Add(UnlimitedStartupTimeout)
	}
	return options.StartupDeadline
}
