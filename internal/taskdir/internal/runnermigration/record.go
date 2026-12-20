package runnermigration

import (
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const Name = "runner-migration.json"

type Record struct {
	SchemaVersion      int                             `json:"schema_version"`
	RootID             string                          `json:"root_id"`
	TaskID             string                          `json:"task_id"`
	SpecSHA256         string                          `json:"spec_sha256"`
	MetaSHA256         string                          `json:"meta_sha256"`
	RunnerExecutable   string                          `json:"runner_executable"`
	RunnerSHA256       string                          `json:"runner_sha256,omitempty"`
	ExecutableIdentity execidentity.ExecutableIdentity `json:"executable_identity,omitempty"`
}

func Eligible(meta *taskmeta.MetaRecord) error {
	if meta.RunnerOwnership != "" || meta.RunnerExecutable == "" {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func Candidate(root, id string, meta *taskmeta.MetaRecord, specSHA256, metaSHA256 string) Record {
	return Record{
		SchemaVersion:      task.SchemaVersion,
		RootID:             root,
		TaskID:             id,
		SpecSHA256:         specSHA256,
		MetaSHA256:         metaSHA256,
		RunnerExecutable:   meta.RunnerExecutable,
		ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
	}
}

func Validate(record Record) error {
	if record.SchemaVersion != task.SchemaVersion || recordid.ValidateRootID(record.RootID) != nil || recordid.ValidateTaskID(record.TaskID) != nil || taskdigest.ValidateSHA256(record.SpecSHA256) != nil || taskdigest.ValidateSHA256(record.MetaSHA256) != nil {
		return fmt.Errorf("%w: invalid managed runner migration record", task.ErrEvidenceFault)
	}
	if record.ExecutableIdentity.Validate() != nil ||
		(record.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 && record.RunnerSHA256 != "") ||
		(record.ExecutableIdentity == "" && taskdigest.ValidateSHA256(record.RunnerSHA256) != nil) {
		return fmt.Errorf("%w: invalid managed runner migration executable identity", task.ErrEvidenceFault)
	}
	if !filepath.IsAbs(record.RunnerExecutable) || filepath.Clean(record.RunnerExecutable) != record.RunnerExecutable {
		return fmt.Errorf("%w: invalid managed runner migration executable", task.ErrEvidenceFault)
	}
	return nil
}

func Match(record Record, root, id string, meta *taskmeta.MetaRecord, specSHA256, metaSHA256 string) error {
	if record.RootID != root || record.TaskID != id || record.SpecSHA256 != specSHA256 || record.MetaSHA256 != metaSHA256 || record.RunnerExecutable != meta.RunnerExecutable || meta.RunnerOwnership != "" {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
