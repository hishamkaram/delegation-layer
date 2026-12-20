// Package projecttoken encodes and parses frozen connector project identities.
// The token describes a binding and grants no access to the current directory.
package projecttoken

import (
	"encoding/base64"
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/pathwire"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type projectContextToken struct {
	Version int                             `json:"version"`
	Project taskdirectory.DirectoryIdentity `json:"project"`
}

type pathProjectContextToken struct {
	Version int                 `json:"version"`
	Project pathProjectIdentity `json:"project"`
}

type pathProjectIdentity struct {
	Path string `json:"path"`
}

type (
	bytePathProjectIdentity struct {
		PathBase64 string `json:"path_base64"`
	}
	bytePathProjectContextToken struct {
		Version int                     `json:"version"`
		Project bytePathProjectIdentity `json:"project"`
	}
)

// Encode returns the canonical token for a validated project identity.
func Encode(identity taskdirectory.DirectoryIdentity) (string, error) {
	if err := identity.Validate(); err != nil {
		return "", err
	}
	var value any = projectContextToken{1, identity}
	if identity.IsPath() {
		value = pathProjectContextToken{Version: 2, Project: pathProjectIdentity{Path: identity.Path}}
	}
	if identity.Kind == taskdirectory.BytePathDirectoryBinding {
		value = bytePathProjectContextToken{Version: 3, Project: bytePathProjectIdentity{PathBase64: base64.StdEncoding.EncodeToString([]byte(identity.Path))}}
	}
	data, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

// Parse decodes an exact canonical token without resolving the live path.
func Parse(token string) (taskdirectory.DirectoryIdentity, error) {
	if len(token) > controlrecord.MaxControlRecordSize {
		return taskdirectory.DirectoryIdentity{}, controlrecord.ErrControlRecordTooBig
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return taskdirectory.DirectoryIdentity{}, taskfault.ErrIdentityMismatch
	}
	var parsed struct {
		Version int             `json:"version"`
		Project json.RawMessage `json:"project"`
	}
	if err = controlrecord.DecodeStrict(data, &parsed); err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	project, err := parseIdentity(parsed.Version, parsed.Project)
	if err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	canonical, err := Encode(project)
	if err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	if canonical != token {
		return taskdirectory.DirectoryIdentity{}, taskfault.ErrIdentityMismatch
	}
	return project, nil
}

func parseIdentity(version int, data []byte) (taskdirectory.DirectoryIdentity, error) {
	var project taskdirectory.DirectoryIdentity
	switch version {
	case 1:
		if err := controlrecord.DecodeStrict(data, &project); err != nil {
			return taskdirectory.DirectoryIdentity{}, err
		}
		if project.IsPath() {
			return taskdirectory.DirectoryIdentity{}, taskfault.ErrIdentityMismatch
		}
	case 2:
		var path pathProjectIdentity
		if err := controlrecord.DecodeStrict(data, &path); err != nil {
			return taskdirectory.DirectoryIdentity{}, err
		}
		project = taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: path.Path}
	case 3:
		var path bytePathProjectIdentity
		if err := controlrecord.DecodeStrict(data, &path); err != nil {
			return taskdirectory.DirectoryIdentity{}, err
		}
		decoded, err := pathwire.DecodePathJSON("", path.PathBase64)
		if err != nil {
			return taskdirectory.DirectoryIdentity{}, err
		}
		project = taskdirectory.DirectoryIdentity{Kind: taskdirectory.BytePathDirectoryBinding, Path: decoded}
	default:
		return taskdirectory.DirectoryIdentity{}, taskfault.ErrIdentityMismatch
	}
	if err := project.Validate(); err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	return project, nil
}
