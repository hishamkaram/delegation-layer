// Package volumeorigin verifies physical continuity across a Darwin reboot.
// It never authorizes a move, adopts a previous identity, or changes a live pin.
package volumeorigin

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/workingdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
)

// Record seals the original device number to this root and this boot.
// Machine and volume identifiers are never written out or used as credentials.
type Record struct {
	Version int    `json:"version"`
	Device  uint64 `json:"device"`
	Boot    string `json:"boot"`
	Digest  string `json:"digest"`
}

type Directory struct {
	Path   string
	RootID string
	Device uint64
	Inode  uint64
}

type Observation struct {
	Directory
	Boot         string
	Machine      [16]byte
	Volume       [16]byte
	BirthSeconds int64
	BirthNanos   int64
}

// Seal uses explicit fields so the current mount number is not inadvertently
// included a second time in the reboot-stable part of the proof.
func (o Observation) Seal() (Record, error) {
	if err := recordid.ValidateRootID(o.RootID); err != nil {
		return Record{}, err
	}
	if !utf8.ValidString(o.Path) || !workingdir.IsCanonicalCwd(o.Path) || o.Device == 0 || o.Inode == 0 || o.BirthSeconds <= 0 || o.BirthNanos < 0 || o.BirthNanos >= 1_000_000_000 ||
		o.Machine == [16]byte{} || o.Volume == [16]byte{} || !strings.HasPrefix(o.Boot, "darwin:boot-session:") || bootid.Compare(o.Boot, o.Boot) != bootid.Same {
		return Record{}, fmt.Errorf("%w: incomplete system volume identity", recordfault.ErrIdentityMismatch)
	}
	digest, err := recordcodec.Digest(struct {
		Domain string
		Origin Observation
	}{"delegate-darwin-data-root-v1", o})
	if err != nil {
		return Record{}, err
	}
	return Record{Version: 1, Device: o.Device, Boot: o.Boot, Digest: digest}, nil
}

func (r Record) Verify(now Observation) error {
	relation := bootid.Compare(r.Boot, now.Boot)
	if relation == bootid.Unknown || now.Device == 0 || (r.Device != now.Device && relation != bootid.Different) {
		return fmt.Errorf("%w: unproven system volume transition", recordfault.ErrIdentityMismatch)
	}
	now.Device, now.Boot = r.Device, r.Boot
	expected, err := now.Seal()
	if err != nil {
		return err
	}
	if expected != r {
		return fmt.Errorf("%w: original system volume or root changed", recordfault.ErrIdentityMismatch)
	}
	return nil
}
