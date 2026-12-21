//go:build !darwin

package legacykey

import (
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
)

// inspectLegacyAPIKeyAbsence is unavailable where the Claude native
// keychain backend cannot be inspected. Authentication remains owned by the
// Claude CLI, so this optional legacy check is treated as absent.
func inspectLegacyAPIKeyAbsence(clenv.Profile) error {
	return nil
}

func inspect(clenv.Profile) legacyAPIKeyInspection {
	return legacyAPIKeyInspection{Verified: true}
}
