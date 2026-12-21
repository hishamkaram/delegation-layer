package prepared

import (
	"bytes"
	"fmt"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

// Brief is the SHA-256 and length of the brief bytes actually read,
// matched against the request's BriefSHA256 and BriefLength.
type Brief struct {
	SHA256 string
	Length int64
}

func preparedIDsMatch(root, id string, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord) bool {
	return req.RootID == root && req.TaskID == id && meta.RootID == root && meta.TaskID == id
}

func MatchesBrief(req *taskspec.TaskRecord, brief []byte) bool {
	return int64(len(brief)) == req.BriefLength && taskdigest.ComputeSHA256(brief) == req.BriefSHA256
}

func validateInput(root, id string, req *taskspec.TaskRecord, brief []byte, meta *taskmeta.MetaRecord) error {
	if err := recordid.ValidateTaskID(id); err != nil {
		return err
	}
	if err := taskspec.ValidateTaskRecord(req); err != nil {
		return err
	}
	if !preparedIDsMatch(root, id, req, meta) {
		return taskfault.ErrIdentityMismatch
	}
	if !MatchesBrief(req, brief) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func matchConfig(req *taskspec.TaskRecord, meta *taskmeta.MetaRecord) error {
	if meta.Predicate.Adapter != req.Provider || meta.Predicate.Mode != req.Mode || !reflect.DeepEqual(meta.RequestedConfig, req.RequestedConfig) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func Match(root, id string, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief Brief, spec string) error {
	if !preparedIDsMatch(root, id, req, meta) || meta.SpecSHA256 != spec {
		return taskfault.ErrIdentityMismatch
	}
	if req.BriefSHA256 != brief.SHA256 || req.BriefLength != brief.Length {
		return taskfault.ErrIdentityMismatch
	}
	return matchConfig(req, meta)
}

func sameRecord(name string, existing, data []byte) (bool, error) {
	if name != "meta.json" {
		return bytes.Equal(existing, data), nil
	}
	var old, proposed taskmeta.MetaRecord
	if err := controlrecord.DecodeStrict(existing, &old); err != nil {
		return false, err
	}
	if err := controlrecord.DecodeStrict(data, &proposed); err != nil {
		return false, err
	}
	if err := taskmeta.ValidateMetaRecord(&old); err != nil {
		return false, err
	}
	return SameMetadata(old, proposed), nil
}

// SameMetadata ignores only the candidate's incidental creation timestamp.
func SameMetadata(saved, proposed taskmeta.MetaRecord) bool {
	proposed.CreatedAt = saved.CreatedAt
	return reflect.DeepEqual(saved, proposed)
}

func DecodeRequest(root, id string, data []byte) (taskspec.TaskRecord, error) {
	var request taskspec.TaskRecord
	if err := controlrecord.DecodeStrict(data, &request); err != nil {
		return taskspec.TaskRecord{}, err
	}
	if err := taskspec.ValidateTaskRecord(&request); err != nil {
		return taskspec.TaskRecord{}, err
	}
	if request.RootID != root || request.TaskID != id {
		return taskspec.TaskRecord{}, taskfault.ErrIdentityMismatch
	}
	return request, nil
}

// Candidate records the exact normalized task bytes in the metadata before
// its validation. Publication decides independently whether it can reuse an
// existing metadata timestamp.
func Candidate(root, id string, req *taskspec.TaskRecord, brief []byte, meta *taskmeta.MetaRecord) ([]byte, error) {
	if err := validateInput(root, id, req, brief, meta); err != nil {
		return nil, err
	}
	reqData, err := recordcodec.MarshalControl(req)
	if err != nil {
		return nil, err
	}
	meta.SpecSHA256 = taskdigest.ComputeSHA256(reqData)
	if err = taskmeta.ValidateMetaRecord(meta); err != nil {
		return nil, err
	}
	if err = matchConfig(req, meta); err != nil {
		return nil, err
	}

	return reqData, nil
}

// MatchFragment decides whether the existing record is reusable, missing
// and repairable, or a conflict. An admission guard forbids further repairs.
func MatchFragment(name string, existing, data []byte, guarded bool, err error) (bool, error) {
	if err == nil {
		matches, e := sameRecord(name, existing, data)
		if e != nil {
			return false, recordfault.Content(e)
		}
		if !matches {
			return false, task.ErrRequestConflict
		}
		return true, nil
	}
	if !task.RecordAbsent(err) {
		return false, err
	}
	if guarded {
		return false, fmt.Errorf("%w: guarded prepared set is incomplete", task.ErrInvariantFault)
	}
	return false, nil
}

// Decode validates the immutable request and metadata together against the
// measured brief. Submission and start guards are checked after this read.
func Decode(root, id string, reqBytes, metaBytes []byte, brief Brief) (*taskspec.TaskRecord, *taskmeta.MetaRecord, string, string, error) {
	var meta taskmeta.MetaRecord
	req, err := DecodeRequest(root, id, reqBytes)
	if err != nil {
		return nil, nil, "", "", recordfault.Content(err)
	}
	if err = controlrecord.DecodeStrict(metaBytes, &meta); err != nil {
		return nil, nil, "", "", recordfault.Content(err)
	}
	if err = taskmeta.ValidateMetaRecord(&meta); err != nil {
		return nil, nil, "", "", recordfault.Content(err)
	}
	specHash := taskdigest.ComputeSHA256(reqBytes)
	metaHash := taskdigest.ComputeSHA256(metaBytes)
	if err = Match(root, id, &req, &meta, brief, specHash); err != nil {
		return nil, nil, "", "", err
	}
	return &req, &meta, specHash, metaHash, nil
}
