// Package controlpath owns the persisted lifetime names shared by control journals.
package controlpath

import (
	"fmt"
)

const (
	IntentName       = "lifetime-intent.json"
	RegistrationName = "lifetime-registration.json"
	WorkerName       = "lifetime-worker.json"
	WorkerWaitName   = "lifetime-worker-wait.json"
	TerminationName  = "lifetime-termination.json"
	UnlaunchedName   = "lifetime-unlaunched.json"
	LaunchPrefix     = "lifetime-launch-"
	LaunchSuffix     = ".json"
)

func LaunchName(sequence uint64) string {
	return fmt.Sprintf("%s%020d%s", LaunchPrefix, sequence, LaunchSuffix)
}
