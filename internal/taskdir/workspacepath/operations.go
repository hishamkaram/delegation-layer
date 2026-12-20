package workspacepath

import (
	"path/filepath"
)

// OperationsDirectory is the state-root entry holding one directory
// per workspace operation journal.
const OperationsDirectory = "workspace-operations"

// WorkspaceArtifactDirectory is the one layout owner for optional workspace
// bytes. Callers validate operation identities before constructing locations.
func WorkspaceArtifactDirectory(root, operationID string) string {
	return filepath.Join(root, OperationsDirectory, operationID, "artifacts")
}
