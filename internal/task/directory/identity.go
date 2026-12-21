package directory

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/pathwire"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/workingdir"
)

// DirectoryIdentity records either a legacy physical binding or a canonical
// path binding. Physical observations used during launch retain the empty kind.
type DirectoryIdentity struct {
	Path       string               `json:"path"`
	PathBase64 string               `json:"path_base64,omitempty"`
	Device     uint64               `json:"device"`
	Inode      uint64               `json:"inode"`
	Kind       DirectoryBindingKind `json:"kind,omitempty"`
}

type DirectoryBindingKind string

const (
	PathDirectoryBinding     DirectoryBindingKind = "path-v1"
	BytePathDirectoryBinding DirectoryBindingKind = "path-v2"
)

// IsPath reports an explicit path binding, never a sentinel inode value.
func (d DirectoryIdentity) IsPath() bool {
	return d.Kind == PathDirectoryBinding || d.Kind == BytePathDirectoryBinding
}

func (d DirectoryIdentity) Validate() error {
	if !workingdir.IsCanonicalCwd(d.Path) || d.PathBase64 != "" {
		return recordfault.ErrIdentityMismatch
	}
	switch d.Kind {
	case "":
		if d.Inode == 0 {
			return recordfault.ErrIdentityMismatch
		}
	case PathDirectoryBinding:
		// Path tokens use JSON; invalid UTF-8 would change the approved path.
		if !utf8.ValidString(d.Path) || d.Device != 0 || d.Inode != 0 {
			return recordfault.ErrIdentityMismatch
		}
	case BytePathDirectoryBinding:
		if utf8.ValidString(d.Path) || d.Device != 0 || d.Inode != 0 {
			return recordfault.ErrIdentityMismatch
		}
	default:
		return recordfault.ErrIdentityMismatch
	}
	return nil
}

// MatchesObservation compares saved authority with a current physical observation.
// It must not replace exact equality of immutable task requests or receipts.
func (d DirectoryIdentity) MatchesObservation(observed DirectoryIdentity) bool {
	if d.Validate() != nil || observed.Validate() != nil || observed.Kind != "" {
		return false
	}
	if d.IsPath() {
		return d.Path == observed.Path
	}
	return d == observed
}

type directoryIdentityJSON DirectoryIdentity

func (d DirectoryIdentity) MarshalJSON() ([]byte, error) {
	wire := directoryIdentityJSON(d)
	if wire.PathBase64 != "" {
		return nil, recordfault.ErrIdentityMismatch
	}
	var err error
	wire.Path, wire.PathBase64, err = pathwire.EncodePathJSON(d.Path)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func (d *DirectoryIdentity) UnmarshalJSON(data []byte) error {
	var wire directoryIdentityJSON
	if err := controlrecord.DecodeStrict(data, &wire); err != nil {
		return err
	}
	path, err := pathwire.DecodePathJSON(wire.Path, wire.PathBase64)
	if err != nil {
		return err
	}
	wire.Path, wire.PathBase64 = path, ""
	*d = DirectoryIdentity(wire)
	return nil
}
