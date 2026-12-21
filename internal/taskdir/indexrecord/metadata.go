package indexrecord

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
)

// IndexMetadata is an allowlist for disposable search indexes. It deliberately
// excludes briefs, environment, executables, purpose text and provider output.
// Its digests identify records, not installed executables or launch authority.
type IndexMetadata struct {
	TaskID, Provider, Model, Effort, Cwd string
	WorkspaceID, TeamID, MemberID        string
	CreatedAt                            time.Time
	CreatedAtKnown                       bool
	RequestDigest, MetadataDigest        string
}

// FromRequest projects a validated request without asserting that metadata exists.
func FromRequest(id string, request *taskspec.TaskRecord, data []byte) IndexMetadata {
	value := IndexMetadata{
		TaskID: id, Provider: request.Provider, Model: request.RequestedConfig.Model, Effort: request.RequestedConfig.Effort,
		Cwd: request.CanonicalCwd, RequestDigest: taskdigest.ComputeSHA256(data),
	}
	if request.Workspace != nil {
		value.WorkspaceID = request.Workspace.ID
	}
	if request.Team != nil {
		value.TeamID, value.MemberID = request.Team.Target.Team.TeamID, request.Team.Target.MemberID
	}
	return value
}

// WithMetadata validates the corresponding metadata before including its creation time.
func (value IndexMetadata) WithMetadata(rootID string, request *taskspec.TaskRecord, metaBytes []byte) (IndexMetadata, error) {
	var err error
	var meta taskmeta.MetaRecord
	if err = controlrecord.DecodeStrict(metaBytes, &meta); err != nil {
		return IndexMetadata{}, err
	}
	if err = taskmeta.ValidateMetaRecord(&meta); err != nil {
		return IndexMetadata{}, err
	}
	// Reuse the prepared-set owner's matching rules without asserting that the
	// brief itself was read: this projection describes only the two records.
	if err = prepared.Match(rootID, value.TaskID, request, &meta, prepared.Brief{SHA256: request.BriefSHA256, Length: request.BriefLength}, value.RequestDigest); err != nil {
		return IndexMetadata{}, err
	}
	value.CreatedAt, err = time.Parse(time.RFC3339Nano, meta.CreatedAt)
	if err != nil {
		return IndexMetadata{}, err
	}
	value.MetadataDigest = taskdigest.ComputeSHA256(metaBytes)
	value.CreatedAtKnown = true
	return value, nil
}
