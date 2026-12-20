package registration

import (
	workspacepath "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
)

// ResourceRequest binds an admission to its one optional managed workspace.
type ResourceRequest struct {
	SchemaVersion int    `json:"schema_version"`
	RootID        string `json:"root_id"`
	WorkspaceID   string `json:"workspace_id"`
	TaskID        string `json:"task_id"`
	RequestSHA256 string `json:"request_sha256"`
	SourceCwd     string `json:"source_cwd"`
	BaseRef       string `json:"base_ref"`
	Container     string `json:"container"`
	BudgetNanos   int64  `json:"budget_nanos"`
}

// AnchorRecord pins the workspace's private parent before Git modifies the
// repository. Its symlink marker points at this journal, not a second owner.
type AnchorRecord struct {
	SchemaVersion int                             `json:"schema_version"`
	WorkspaceID   string                          `json:"workspace_id"`
	Path          string                          `json:"path"`
	Identity      workspacepath.DirectoryIdentity `json:"identity"`
}

// Registration records Git's validated administrative and checkout coordinates.
type Registration struct {
	SchemaVersion         int                             `json:"schema_version"`
	WorkspaceID           string                          `json:"workspace_id"`
	SourceRoot            string                          `json:"source_root"`
	CommonDir             string                          `json:"common_dir"`
	GitDir                string                          `json:"git_dir"`
	AdminDir              string                          `json:"admin_dir"`
	AdminBacklink         string                          `json:"admin_backlink"`
	CheckoutPath          string                          `json:"checkout_path"`
	CanonicalCwd          string                          `json:"canonical_cwd"`
	RelativeCwd           string                          `json:"relative_cwd"`
	BaseOID               string                          `json:"base_oid"`
	ObjectFormat          string                          `json:"object_format"`
	BaseRef               string                          `json:"base_ref"`
	SourceChangesExcluded bool                            `json:"source_changes_excluded"`
	ContainerIdentity     workspacepath.DirectoryIdentity `json:"container_identity"`
	CheckoutIdentity      workspacepath.DirectoryIdentity `json:"checkout_identity"`
}
