// Package remotedata owns recorded remote byte paths and rooted directory access.
// Records and lifecycle authority remain with their existing task/store owners.
package remotedata

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/remotedata/internal/ownedpath"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
)

type Role string

const (
	Origin      Role = "origin"
	Destination Role = "destination"
)

type Family string

const (
	Snapshot Family = "snapshot"
	Inputs   Family = "inputs"
	Outputs  Family = "outputs"
)

type Location struct {
	Root   string
	RootID string
	TaskID string
	Layout taskremote.RemoteDataLayout
	Family Family
	Role   Role
}

func Path(layout taskremote.RemoteDataLayout, root, rootID, id string, family Family) (string, error) {
	if err := layout.Validate(); err != nil {
		return "", err
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return "", fmt.Errorf("remote data root must be canonical and absolute")
	}
	if err := recordid.ValidateRootID(rootID); err != nil {
		return "", err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return "", err
	}
	legacy := ""
	switch family {
	case Snapshot:
		legacy = "remote-snapshots"
	case Inputs:
		legacy = "remote-inputs"
	case Outputs:
		legacy = "remote-outputs"
	default:
		return "", fmt.Errorf("invalid remote data family")
	}
	if layout == taskremote.RemoteDataLegacy {
		return filepath.Join(filepath.Dir(root), "."+filepath.Base(root)+"."+legacy, rootID, id), nil
	}
	return filepath.Join(filepath.Dir(root), "."+filepath.Base(root)+".remote-data", rootID, id, string(family)), nil
}

func InputWorkspace(layout taskremote.RemoteDataLayout, root, rootID, id string) (string, error) {
	p, e := Path(layout, root, rootID, id, Inputs)
	return filepath.Join(p, "workspace"), e
}

// Classify describes an owned family from a canonical native path; the caller
// validates its recorded root and task before granting authority.
func Classify(cwd string) (Location, bool, error) {
	if !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd {
		return Location{}, false, nil
	}
	volume := filepath.VolumeName(cwd)
	parts := strings.Split(strings.TrimPrefix(cwd[len(volume):], string(filepath.Separator)), string(filepath.Separator))
	for i, part := range parts {
		loc, ok := classifyComponent(parts, i, part)
		if !ok {
			continue
		}
		parent := volume + string(filepath.Separator) + filepath.Join(parts[:i]...)
		loc.Root = filepath.Join(parent, loc.Root)
		return loc, true, nil
	}
	return Location{}, false, nil
}

func classifyComponent(parts []string, index int, name string) (Location, bool) {
	var loc Location
	if !strings.HasPrefix(name, ".") || index+2 >= len(parts) {
		return loc, false
	}
	suffixes := []struct {
		suffix string
		family Family
		layout taskremote.RemoteDataLayout
	}{
		{".remote-data", "", taskremote.RemoteDataOrganized},
		{".remote-snapshots", Snapshot, taskremote.RemoteDataLegacy},
		{".remote-inputs", Inputs, taskremote.RemoteDataLegacy},
		{".remote-outputs", Outputs, taskremote.RemoteDataLegacy},
	}
	for _, candidate := range suffixes {
		if strings.HasSuffix(name, candidate.suffix) {
			loc.Root = strings.TrimSuffix(name[1:], candidate.suffix)
			loc.Family, loc.Layout = candidate.family, candidate.layout
			break
		}
	}
	if loc.Root == "" {
		return loc, false
	}
	loc.RootID, loc.TaskID = parts[index+1], parts[index+2]
	if recordid.ValidateRootID(loc.RootID) != nil || recordid.ValidateTaskID(loc.TaskID) != nil {
		return loc, false
	}
	if loc.Layout == taskremote.RemoteDataOrganized {
		if index+3 >= len(parts) {
			return loc, false
		}
		loc.Family = Family(parts[index+3])
	}
	switch loc.Family {
	case Snapshot:
		loc.Role = Origin
	case Inputs, Outputs:
		loc.Role = Destination
	default:
		return loc, false
	}
	return loc, true
}

func Open(layout taskremote.RemoteDataLayout, root, rootID, id string, family Family, create bool) (*os.Root, error) {
	path, err := Path(layout, root, rootID, id, family)
	if err != nil {
		return nil, err
	}
	return ownedpath.Open(filepath.Dir(root), path, create)
}

func LayoutVersion(layout taskremote.RemoteDataLayout) int {
	if layout == taskremote.RemoteDataOrganized {
		return 2
	}
	return 1
}

func Families(role Role) []Family {
	if role == Origin {
		return []Family{Snapshot}
	}
	return []Family{Inputs, Outputs}
}
